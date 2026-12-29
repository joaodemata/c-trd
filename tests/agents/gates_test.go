package agents_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"c_trd/agents"
	cmm "c_trd/common"
	"c_trd/models"
)

func f64(value float64) *float64 { return &value }

// closedTrade operacion cerrada de la variante con el resultado en R y la salida en el dia dado
func closedTrade(variant string, r float64, exitDay int) models.BacktestTrade {
	exit := time.Date(2026, 1, exitDay, 0, 0, 0, 0, time.UTC)
	price := 100.0
	return models.BacktestTrade{Variant: variant, ExitReason: cmm.BacktestExitTakeProfit, ExitAt: &exit, ExitPrice: &price, RMultiple: f64(r)}
}

func requireFloat(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		t.Errorf("%s = %v, se esperaba %v", name, got, want)
	}
}

func TestComputeJudgeMetrics(t *testing.T) {
	t.Parallel()

	// 10 operaciones TRIGGER_ONLY desordenadas por salida: las 3 ultimas por fecha (dias 8, 9 y 10) son el fuera de muestra
	trades := []models.BacktestTrade{
		closedTrade(cmm.BacktestVariantTriggerOnly, 3, 10),
		closedTrade(cmm.BacktestVariantTriggerOnly, -1, 1),
		closedTrade(cmm.BacktestVariantTriggerOnly, 2, 2),
		closedTrade(cmm.BacktestVariantTriggerOnly, -1, 3),
		closedTrade(cmm.BacktestVariantTriggerOnly, 1, 4),
		closedTrade(cmm.BacktestVariantTriggerOnly, -1, 5),
		closedTrade(cmm.BacktestVariantTriggerOnly, 1, 6),
		closedTrade(cmm.BacktestVariantTriggerOnly, -1, 7),
		closedTrade(cmm.BacktestVariantTriggerOnly, -1, 8),
		closedTrade(cmm.BacktestVariantTriggerOnly, 1, 9),
		// No cuentan: otra variante y una sin salida
		closedTrade(cmm.BacktestVariantWithConditions, 50, 11),
		{Variant: cmm.BacktestVariantTriggerOnly, ExitReason: cmm.BacktestExitEndOfData},
	}
	results := models.BacktestMetrics{TradeCount: 10, AverageR: f64(0.3), MaxDrawdownR: f64(2)}

	metrics := agents.ComputeJudgeMetrics(results, trades)

	if metrics.ClosedTrades != 10 {
		t.Errorf("closedTrades = %d, se esperaba el tradeCount del backtester", metrics.ClosedTrades)
	}
	requireFloat(t, "averageR", metrics.AverageR, 0.3)
	requireFloat(t, "maxDrawdownR", metrics.MaxDrawdownR, 2)
	if metrics.OutOfSampleTrades != 3 {
		t.Errorf("outOfSampleTrades = %d, se esperaba 3", metrics.OutOfSampleTrades)
	}
	// Dias 8, 9 y 10: -1, 1 y 3
	requireFloat(t, "outOfSampleAverageR", metrics.OutOfSampleAverageR, 1)
	// Ganancia bruta 3+2+1+1+1 = 8; el 10% mejor (1 operacion) aporta 3
	requireFloat(t, "topTradesProfitPct", metrics.TopTradesProfitPct, 3.0/8*100)
}

func TestComputeJudgeMetrics_NoClosedTrades(t *testing.T) {
	t.Parallel()

	metrics := agents.ComputeJudgeMetrics(models.BacktestMetrics{}, []models.BacktestTrade{})
	if metrics.ClosedTrades != 0 || metrics.AverageR != nil || metrics.OutOfSampleAverageR != nil || metrics.TopTradesProfitPct != nil {
		t.Errorf("metricas = %+v, se esperaban vacias", metrics)
	}

	// Solo perdidas: no hay ganancia bruta con que medir la concentracion
	losses := agents.ComputeJudgeMetrics(models.BacktestMetrics{TradeCount: 2}, []models.BacktestTrade{
		closedTrade(cmm.BacktestVariantTriggerOnly, -1, 1), closedTrade(cmm.BacktestVariantTriggerOnly, -1, 2),
	})
	if losses.TopTradesProfitPct != nil {
		t.Errorf("topTradesProfitPct = %v, se esperaba null sin ganancias", *losses.TopTradesProfitPct)
	}
	requireFloat(t, "outOfSampleAverageR", losses.OutOfSampleAverageR, -1)
}

func TestEvaluateGates(t *testing.T) {
	t.Parallel()

	thresholds := agents.DefaultJudgeThresholds()
	passing := agents.JudgeMetrics{
		ClosedTrades: 10, AverageR: f64(0.2), MaxDrawdownR: f64(15), TopTradesProfitPct: f64(70),
		OutOfSampleTrades: 3, OutOfSampleAverageR: f64(0.1),
	}

	tests := []struct {
		name       string
		change     func(*agents.JudgeMetrics)
		wantFailed string
	}{
		{"en los limites pasa", func(*agents.JudgeMetrics) {}, ""},
		{"pocas operaciones", func(m *agents.JudgeMetrics) { m.ClosedTrades = 9 }, "min_closed_trades"},
		{"R promedio en cero", func(m *agents.JudgeMetrics) { m.AverageR = f64(0) }, "min_average_r"},
		{"sin R promedio", func(m *agents.JudgeMetrics) { m.AverageR = nil }, "min_average_r"},
		{"fuera de muestra negativo", func(m *agents.JudgeMetrics) { m.OutOfSampleAverageR = f64(-0.1) }, "min_out_of_sample_average_r"},
		{"caida mayor", func(m *agents.JudgeMetrics) { m.MaxDrawdownR = f64(15.5) }, "max_drawdown_r"},
		{"ganancia concentrada", func(m *agents.JudgeMetrics) { m.TopTradesProfitPct = f64(71) }, "max_top_trades_profit_pct"},
		{"sin concentracion medible", func(m *agents.JudgeMetrics) { m.TopTradesProfitPct = nil }, "max_top_trades_profit_pct"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			metrics := passing
			tt.change(&metrics)
			gates := agents.EvaluateGates(metrics, thresholds)

			failed := []string{}
			for _, gate := range gates {
				if !gate.Passed {
					failed = append(failed, gate.Name)
				}
			}
			if tt.wantFailed == "" {
				if len(failed) != 0 || !agents.AllGatesPassed(gates) {
					t.Fatalf("gates fallidos = %v, se esperaba ninguno", failed)
				}
				return
			}
			if len(failed) != 1 || failed[0] != tt.wantFailed || agents.AllGatesPassed(gates) {
				t.Errorf("gates fallidos = %v, se esperaba solo %s", failed, tt.wantFailed)
			}
		})
	}
}

func TestEnforceJudgeDecision(t *testing.T) {
	t.Parallel()

	passed := []agents.GateResult{{Name: "min_closed_trades", Passed: true}}
	failed := []agents.GateResult{{Name: "min_closed_trades", Passed: false}}
	approved := agents.FinancialJudgeOutput{Decision: cmm.AgentJudgeDecisionApproved, Score: 80, Reasons: []agents.JudgeReason{}}

	if got := agents.EnforceJudgeDecision(approved, passed); got.Decision != cmm.AgentJudgeDecisionApproved || len(got.Reasons) != 0 {
		t.Errorf("aprobado con gates y score = %+v, debia mantenerse", got)
	}
	if got := agents.EnforceJudgeDecision(approved, failed); got.Decision != cmm.AgentJudgeDecisionRejected || len(got.Reasons) != 1 {
		t.Errorf("aprobado con un gate fallido = %+v, se esperaba REJECTED con la razon", got)
	}
	lowScore := approved
	lowScore.Score = agents.JudgeMinScore - 1
	if got := agents.EnforceJudgeDecision(lowScore, passed); got.Decision != cmm.AgentJudgeDecisionRejected {
		t.Errorf("aprobado con score %d = %s, se esperaba REJECTED", lowScore.Score, got.Decision)
	}
	changes := agents.FinancialJudgeOutput{Decision: cmm.AgentJudgeDecisionChangesRequested, Score: 30}
	if got := agents.EnforceJudgeDecision(changes, failed); got.Decision != cmm.AgentJudgeDecisionChangesRequested {
		t.Errorf("CHANGES_REQUESTED = %s, solo se corrige APPROVED", got.Decision)
	}
}

func TestLimitJudgeReworks(t *testing.T) {
	t.Parallel()

	changes := agents.FinancialJudgeOutput{Decision: cmm.AgentJudgeDecisionChangesRequested, Reasons: []agents.JudgeReason{}}
	if got := agents.LimitJudgeReworks(changes, agents.MaxJudgeReworks-1); got.Decision != cmm.AgentJudgeDecisionChangesRequested {
		t.Errorf("con %d correcciones = %s, todavia se puede corregir", agents.MaxJudgeReworks-1, got.Decision)
	}
	got := agents.LimitJudgeReworks(changes, agents.MaxJudgeReworks)
	if got.Decision != cmm.AgentJudgeDecisionRejected || len(got.Reasons) != 1 || !strings.Contains(got.Reasons[0].Comment, "limite") {
		t.Errorf("con el limite alcanzado = %+v, se esperaba REJECTED con la razon", got)
	}
	approved := agents.FinancialJudgeOutput{Decision: cmm.AgentJudgeDecisionApproved}
	if got := agents.LimitJudgeReworks(approved, 10); got.Decision != cmm.AgentJudgeDecisionApproved {
		t.Errorf("APPROVED = %s, el limite solo aplica a CHANGES_REQUESTED", got.Decision)
	}
}

func TestValidateJudgeOutput(t *testing.T) {
	t.Parallel()

	valid := agents.FinancialJudgeOutput{
		Decision: cmm.AgentJudgeDecisionChangesRequested, Score: 50, Summary: "Buena idea, stop muy ajustado",
		Reasons:         []agents.JudgeReason{{Metric: "averageR", Value: "0.1", Impact: "POSITIVE", Comment: "edge chico"}},
		RequiredChanges: []agents.RequiredChange{{TargetAgent: agents.AgentPineAuthor, Change: "stop a 2 ATR"}},
	}
	requireNoProblems(t, agents.ValidateJudgeOutput(valid))

	tests := []struct {
		name   string
		change func(*agents.FinancialJudgeOutput)
		want   string
	}{
		{"decision desconocida", func(o *agents.FinancialJudgeOutput) { o.Decision = "MAYBE" }, "decision="},
		{"score fuera de rango", func(o *agents.FinancialJudgeOutput) { o.Score = 101 }, "score=101"},
		{"sin resumen", func(o *agents.FinancialJudgeOutput) { o.Summary = " " }, "summary vacio"},
		{"sin razones", func(o *agents.FinancialJudgeOutput) { o.Reasons = nil }, "al menos una razon"},
		{"impacto invalido", func(o *agents.FinancialJudgeOutput) { o.Reasons[0].Impact = "BAD" }, "reasons[0].impact"},
		{"cambios sin destino", func(o *agents.FinancialJudgeOutput) { o.RequiredChanges = nil }, "al menos un requiredChanges"},
		{"agente invalido", func(o *agents.FinancialJudgeOutput) { o.RequiredChanges[0].TargetAgent = "CEO" }, "targetAgent"},
		{"cambio vacio", func(o *agents.FinancialJudgeOutput) { o.RequiredChanges[0].Change = "" }, "change vacio"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := valid
			out.Reasons = append([]agents.JudgeReason{}, valid.Reasons...)
			out.RequiredChanges = append([]agents.RequiredChange{}, valid.RequiredChanges...)
			tt.change(&out)
			requireProblem(t, agents.ValidateJudgeOutput(out), tt.want)
		})
	}

	// APPROVED y REJECTED no necesitan cambios
	approved := valid
	approved.Decision = cmm.AgentJudgeDecisionApproved
	approved.RequiredChanges = []agents.RequiredChange{}
	requireNoProblems(t, agents.ValidateJudgeOutput(approved))
}
