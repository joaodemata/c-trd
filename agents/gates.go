package agents

import (
	"fmt"
	"math"
	"sort"

	cmm "c_trd/common"
	"c_trd/models"
)

// ---------- Metricas y gates del Financial Judge (el LLM nunca calcula numeros) ----------

// Los gates miran la variante TRIGGER_ONLY del backtest (la señal del Pine sola): tiene mas operaciones que la variante
// con condiciones, que el juez recibe completa para opinar si las condiciones agregan valor

const (
	// Score minimo para que APPROVED se mantenga
	JudgeMinScore = 65
	// Correcciones (CHANGES_REQUESTED) por tesis: con este numero ya hecho, otro CHANGES_REQUESTED se rechaza
	MaxJudgeReworks = 2
	// Parte final de las operaciones cerradas (por fecha de salida) que se mide como fuera de muestra
	judgeOutOfSampleShare = 0.3
	// Parte de las mejores operaciones con la que se mide la concentracion de la ganancia
	judgeTopTradesShare = 0.1
)

// JudgeMetrics numeros que miran los gates, calculados en Go sobre la variante TRIGGER_ONLY. null si no hay
// operaciones cerradas con que calcularlos
type JudgeMetrics struct {
	ClosedTrades int      `json:"closedTrades"`
	AverageR     *float64 `json:"averageR"`
	MaxDrawdownR *float64 `json:"maxDrawdownR"`
	// % de la ganancia bruta en R que aportan el 10% mejor de las operaciones (redondeado hacia arriba)
	TopTradesProfitPct *float64 `json:"topTradesProfitPct"`
	// El ultimo 30% de las operaciones cerradas, ordenadas por salida
	OutOfSampleTrades   int      `json:"outOfSampleTrades"`
	OutOfSampleAverageR *float64 `json:"outOfSampleAverageR"`
}

// closedTriggerOnlyTrades operaciones cerradas de la variante TRIGGER_ONLY (con salida y resultado en R) ordenadas por
// fecha de salida, las mismas que usa backtest.ComputeMetrics
func closedTriggerOnlyTrades(trades []models.BacktestTrade) []models.BacktestTrade {
	closed := []models.BacktestTrade{}
	for _, trade := range trades {
		if trade.Variant == cmm.BacktestVariantTriggerOnly && trade.ExitAt != nil && trade.RMultiple != nil {
			closed = append(closed, trade)
		}
	}
	sort.SliceStable(closed, func(i, j int) bool { return closed[i].ExitAt.Before(*closed[j].ExitAt) })
	return closed
}

// ComputeJudgeMetrics metricas de la corrida para los gates. results son las metricas que guardo el backtester
func ComputeJudgeMetrics(results models.BacktestMetrics, trades []models.BacktestTrade) JudgeMetrics {
	metrics := JudgeMetrics{ClosedTrades: results.TradeCount, AverageR: results.AverageR, MaxDrawdownR: results.MaxDrawdownR}

	closed := closedTriggerOnlyTrades(trades)
	if len(closed) == 0 {
		return metrics
	}

	cut := int(float64(len(closed)) * (1 - judgeOutOfSampleShare))
	outOfSample := closed[cut:]
	metrics.OutOfSampleTrades = len(outOfSample)
	if len(outOfSample) > 0 {
		var total float64
		for _, trade := range outOfSample {
			total += *trade.RMultiple
		}
		average := total / float64(len(outOfSample))
		metrics.OutOfSampleAverageR = &average
	}

	rs := make([]float64, 0, len(closed))
	var grossWin float64
	for _, trade := range closed {
		rs = append(rs, *trade.RMultiple)
		if *trade.RMultiple > 0 {
			grossWin += *trade.RMultiple
		}
	}
	if grossWin > 0 {
		sort.Sort(sort.Reverse(sort.Float64Slice(rs)))
		top := int(math.Ceil(float64(len(rs)) * judgeTopTradesShare))
		var topWin float64
		for _, r := range rs[:top] {
			if r > 0 {
				topWin += r
			}
		}
		share := topWin / grossWin * 100
		metrics.TopTradesProfitPct = &share
	}

	return metrics
}

// JudgeThresholds limites duros de los gates
type JudgeThresholds struct {
	MinClosedTrades int `json:"minClosedTrades"`
	// Exclusivos: el promedio debe ser mayor
	MinAverageR            float64 `json:"minAverageR"`
	MinOutOfSampleAverageR float64 `json:"minOutOfSampleAverageR"`
	// Inclusivos: el valor puede ser igual
	MaxDrawdownR          float64 `json:"maxDrawdownR"`
	MaxTopTradesProfitPct float64 `json:"maxTopTradesProfitPct"`
}

// DefaultJudgeThresholds los limites que eligio el usuario (conjunto "lenient")
func DefaultJudgeThresholds() JudgeThresholds {
	return JudgeThresholds{
		MinClosedTrades:        10,
		MinAverageR:            0,
		MinOutOfSampleAverageR: 0,
		MaxDrawdownR:           15,
		MaxTopTradesProfitPct:  70,
	}
}

// GateResult resultado de un gate. Value es null si la metrica no se pudo calcular (el gate falla)
type GateResult struct {
	Name      string   `json:"name"`
	Rule      string   `json:"rule"` // >=, > o <=
	Threshold float64  `json:"threshold"`
	Value     *float64 `json:"value"`
	Passed    bool     `json:"passed"`
}

func gate(name string, rule string, threshold float64, value *float64) GateResult {
	result := GateResult{Name: name, Rule: rule, Threshold: threshold, Value: value}
	if value == nil {
		return result
	}
	switch rule {
	case ">=":
		result.Passed = *value >= threshold
	case ">":
		result.Passed = *value > threshold
	case "<=":
		result.Passed = *value <= threshold
	}
	return result
}

// EvaluateGates aplica los limites a las metricas. Si uno falla, el juez no puede aprobar
func EvaluateGates(m JudgeMetrics, th JudgeThresholds) []GateResult {
	closed := float64(m.ClosedTrades)
	return []GateResult{
		gate("min_closed_trades", ">=", float64(th.MinClosedTrades), &closed),
		gate("min_average_r", ">", th.MinAverageR, m.AverageR),
		gate("min_out_of_sample_average_r", ">", th.MinOutOfSampleAverageR, m.OutOfSampleAverageR),
		gate("max_drawdown_r", "<=", th.MaxDrawdownR, m.MaxDrawdownR),
		gate("max_top_trades_profit_pct", "<=", th.MaxTopTradesProfitPct, m.TopTradesProfitPct),
	}
}

func AllGatesPassed(gates []GateResult) bool {
	for _, g := range gates {
		if !g.Passed {
			return false
		}
	}
	return true
}

// EnforceJudgeDecision aplica la regla dura sobre la salida del agente 4: con un gate fallido o un score menor a
// JudgeMinScore nunca queda APPROVED (pasa a REJECTED con la razon)
func EnforceJudgeDecision(out FinancialJudgeOutput, gates []GateResult) FinancialJudgeOutput {
	gatesPassed := AllGatesPassed(gates)
	lowScore := out.Score < JudgeMinScore
	if out.Decision == cmm.AgentJudgeDecisionApproved && (!gatesPassed || lowScore) {
		out.Decision = cmm.AgentJudgeDecisionRejected
		out.Reasons = append(out.Reasons, JudgeReason{
			Metric: "gates", Value: fmt.Sprintf("gates_ok=%v score=%d", gatesPassed, out.Score),
			Impact: "NEGATIVE", Comment: fmt.Sprintf("Aprobacion anulada por el backend: gate fallido o score < %d", JudgeMinScore),
		})
	}
	return out
}

// LimitJudgeReworks con MaxJudgeReworks correcciones ya hechas, un CHANGES_REQUESTED pasa a REJECTED
func LimitJudgeReworks(out FinancialJudgeOutput, reworksDone int) FinancialJudgeOutput {
	if out.Decision == cmm.AgentJudgeDecisionChangesRequested && reworksDone >= MaxJudgeReworks {
		out.Decision = cmm.AgentJudgeDecisionRejected
		out.Reasons = append(out.Reasons, JudgeReason{
			Metric: "reworks", Value: fmt.Sprintf("%d", reworksDone), Impact: "NEGATIVE",
			Comment: fmt.Sprintf("Se pidieron cambios con el limite de %d correcciones ya alcanzado: se rechaza", MaxJudgeReworks),
		})
	}
	return out
}
