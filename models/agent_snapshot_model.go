package models

import (
	"math"
	"sort"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Resumenes que leen los agentes de la empresa (snapshot semanal). No son colecciones: los servicios los arman a partir
// de condition_evaluations, opportunities, backtest_runs, agent_theses, agent_runs y agent_proposals, y los
// constructores de este archivo los compactan para que el snapshot quepa en el prompt de claude -p

// Largo maximo de los textos libres del historial (tesis, razonamientos, comentarios y errores)
const (
	AgentSnapshotTextMax  = 600
	AgentSnapshotErrorMax = 300
)

// ---------------------------------------------------------------------------------------------------------------------
// Señales: estado reciente de cada condicion evaluada por el cron

// AgentSignalReading ultima lectura correcta de un dia: lo que midio el callback
type AgentSignalReading struct {
	ExecutedAt time.Time  `bson:"executed_at"`
	Value      float64    `bson:"value"`
	AsOf       *time.Time `bson:"as_of"`
	Accepted   bool       `bson:"accepted"`
}

// AgentSignalDay evaluaciones de una condicion en un dia (UTC), agrupadas por el servicio
type AgentSignalDay struct {
	IDCondition           primitive.ObjectID  `bson:"id_condition"`
	Day                   time.Time           `bson:"day"`
	Evaluations           int                 `bson:"evaluations"`
	Failures              int                 `bson:"failures"`
	AcceptedCount         int                 `bson:"accepted_count"`
	LastExecutedAt        time.Time           `bson:"last_executed_at"`
	LastEvaluated         bool                `bson:"last_evaluated"`
	LastErrorTrackingCode *string             `bson:"last_error_tracking_code"`
	LastReading           *AgentSignalReading `bson:"last_reading" description:"null si ninguna evaluacion del dia fue correcta"`
}

// AgentSignalSummary estado reciente de una condicion: ultimo valor, valores de hace 7 y 30 dias, rango, desde cuando
// esta en el estado actual y cuantas veces se cumplio en la ventana
type AgentSignalSummary struct {
	IDCondition    string     `json:"idCondition"`
	TagCondition   string     `json:"tagCondition"`
	Value          *float64   `json:"value" description:"Ultimo valor medido, null si no hubo lecturas correctas"`
	AsOf           *time.Time `json:"asOf" description:"Fecha del ultimo valor (la del proveedor o la de la ejecucion)"`
	Value7d        *float64   `json:"value7d" description:"Ultimo valor con fecha de hace 7 dias o mas"`
	Value30d       *float64   `json:"value30d" description:"Ultimo valor con fecha de hace 30 dias o mas"`
	Min            *float64   `json:"min"`
	Max            *float64   `json:"max"`
	Accepted       bool       `json:"accepted" description:"Si la ultima lectura cumplio la condicion"`
	StateSince     *time.Time `json:"stateSince" description:"Primera lectura del estado actual (accepted) dentro de la ventana"`
	AcceptedPct    *float64   `json:"acceptedPct" description:"% de lecturas correctas que cumplieron la condicion"`
	Evaluations    int        `json:"evaluations"`
	Failures       int        `json:"failures"`
	LastExecutedAt *time.Time `json:"lastExecutedAt"`
	LastErrorCode  *string    `json:"lastErrorCode" description:"Tracking code si la ultima evaluacion fallo, si no null"`
}

// NewAgentSignalSummary resume los dias de una condicion. now es la fecha del snapshot, contra la que se miden 7 y 30 dias
func NewAgentSignalSummary(idCondition primitive.ObjectID, tagCondition string, days []AgentSignalDay, now time.Time) AgentSignalSummary {
	summary := AgentSignalSummary{IDCondition: idCondition.Hex(), TagCondition: tagCondition}

	ordered := make([]AgentSignalDay, len(days))
	copy(ordered, days)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Day.Before(ordered[j].Day) })

	readings := make([]AgentSignalReading, 0, len(ordered))
	acceptedCount := 0
	for _, day := range ordered {
		summary.Evaluations += day.Evaluations
		summary.Failures += day.Failures
		acceptedCount += day.AcceptedCount
		if day.LastReading != nil {
			readings = append(readings, *day.LastReading)
		}
	}

	if len(ordered) > 0 {
		last := ordered[len(ordered)-1]
		lastExecutedAt := last.LastExecutedAt
		summary.LastExecutedAt = &lastExecutedAt
		if !last.LastEvaluated {
			summary.LastErrorCode = last.LastErrorTrackingCode
		}
	}

	if okCount := summary.Evaluations - summary.Failures; okCount > 0 {
		pct := roundTo(float64(acceptedCount)*100/float64(okCount), 1)
		summary.AcceptedPct = &pct
	}

	if len(readings) == 0 {
		return summary
	}

	latest := readings[len(readings)-1]
	value := latest.Value
	asOf := readingDate(latest)
	summary.Value = &value
	summary.AsOf = &asOf
	summary.Accepted = latest.Accepted
	summary.Value7d = valueAtOrBefore(readings, now.AddDate(0, 0, -7))
	summary.Value30d = valueAtOrBefore(readings, now.AddDate(0, 0, -30))

	minValue, maxValue := latest.Value, latest.Value
	for _, reading := range readings {
		minValue = min(minValue, reading.Value)
		maxValue = max(maxValue, reading.Value)
	}
	summary.Min = &minValue
	summary.Max = &maxValue

	// Racha del estado actual: se recorre hacia atras mientras accepted no cambie
	since := latest.ExecutedAt
	for i := len(readings) - 1; i >= 0 && readings[i].Accepted == latest.Accepted; i-- {
		since = readings[i].ExecutedAt
	}
	summary.StateSince = &since

	return summary
}

// NewAgentSignalSummaries resume cada condicion con sus dias (tambien las que no tienen evaluaciones en la ventana),
// ordenadas por tag
func NewAgentSignalSummaries(conditions map[primitive.ObjectID]string, days []AgentSignalDay, now time.Time) []AgentSignalSummary {
	byCondition := map[primitive.ObjectID][]AgentSignalDay{}
	for _, day := range days {
		byCondition[day.IDCondition] = append(byCondition[day.IDCondition], day)
	}

	result := make([]AgentSignalSummary, 0, len(conditions))
	for idCondition, tag := range conditions {
		result = append(result, NewAgentSignalSummary(idCondition, tag, byCondition[idCondition], now))
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].TagCondition != result[j].TagCondition {
			return result[i].TagCondition < result[j].TagCondition
		}
		return result[i].IDCondition < result[j].IDCondition
	})
	return result
}

// readingDate fecha del dato: la del proveedor o, si no la trae, la de la ejecucion
func readingDate(reading AgentSignalReading) time.Time {
	if reading.AsOf != nil {
		return *reading.AsOf
	}
	return reading.ExecutedAt
}

// valueAtOrBefore ultimo valor con fecha del dato igual o anterior a limit (readings ordenadas de la mas antigua a la
// mas reciente), null si no hay
func valueAtOrBefore(readings []AgentSignalReading, limit time.Time) *float64 {
	for i := len(readings) - 1; i >= 0; i-- {
		if !readingDate(readings[i]).After(limit) {
			value := readings[i].Value
			return &value
		}
	}
	return nil
}

// ---------------------------------------------------------------------------------------------------------------------
// Rendimiento: resultado de las oportunidades cerradas y ultimo backtest de cada trigger

// AgentOpportunityOutcome campos de una oportunidad cerrada que lee el servicio
type AgentOpportunityOutcome struct {
	IDTrigger              primitive.ObjectID `bson:"id_trigger"`
	TagTrigger             string             `bson:"tag_trigger"`
	TagAsset               string             `bson:"tag_asset"`
	TagAction              string             `bson:"tag_action"`
	TagStatus              string             `bson:"tag_status"`
	PriceActiveOpportunity *float64           `bson:"price_active_opportunity"`
	PriceAchieved          *float64           `bson:"price_achieved"`
	TagCancelReason        *string            `bson:"tag_cancel_reason"`
}

// AgentBacktestRow campos del ultimo backtest exitoso de un trigger que lee el servicio
type AgentBacktestRow struct {
	IDTrigger               primitive.ObjectID `bson:"_id"`
	TagTrigger              string             `bson:"tag_trigger"`
	TagAsset                string             `bson:"tag_asset"`
	TagAction               string             `bson:"tag_action"`
	TagCandlestickTimeframe string             `bson:"tag_candlestick_timeframe"`
	DatasetFirstBarAt       time.Time          `bson:"dataset_first_bar_at"`
	DatasetLastBarAt        time.Time          `bson:"dataset_last_bar_at"`
	FinishedAt              *time.Time         `bson:"finished_at"`
	Results                 *BacktestResults   `bson:"results"`
}

// AgentOpportunityCounts oportunidades cerradas por estado
type AgentOpportunityCounts struct {
	Finished int `json:"finished"`
	Expired  int `json:"expired"`
	Canceled int `json:"canceled"`
}

// AgentBacktestMetrics metricas principales de una variante del backtest
type AgentBacktestMetrics struct {
	TradeCount    int      `json:"tradeCount"`
	HitRate       *float64 `json:"hitRate"`
	ExpectancyPct *float64 `json:"expectancyPct"`
	AverageR      *float64 `json:"averageR"`
	MaxDrawdownR  *float64 `json:"maxDrawdownR"`
}

// AgentTriggerVersion version de un trigger que lee el servicio. Al editar un trigger se borra logicamente el anterior
// y el nuevo guarda en id_reference_root el primero de la cadena (la raiz), que es null en la raiz misma
type AgentTriggerVersion struct {
	ID              primitive.ObjectID  `bson:"_id"`
	IdReferenceRoot *primitive.ObjectID `bson:"id_reference_root"`
	Tag             string              `bson:"tag"`
	TagAsset        string              `bson:"tag_asset"`
	TagAction       string              `bson:"tag_action"`
	LogicalDelete   bool                `bson:"logical_delete"`
	CreatedDate     time.Time           `bson:"created_date"`
}

// AgentBacktestSummary ultimo backtest exitoso de un trigger, de cualquiera de sus versiones
type AgentBacktestSummary struct {
	IDTrigger      string               `json:"idTrigger" description:"Version del trigger sobre la que se corrio"`
	Timeframe      string               `json:"timeframe"`
	FirstBarAt     time.Time            `json:"firstBarAt"`
	LastBarAt      time.Time            `json:"lastBarAt"`
	FinishedAt     *time.Time           `json:"finishedAt"`
	TriggerOnly    AgentBacktestMetrics `json:"triggerOnly"`
	WithConditions AgentBacktestMetrics `json:"withConditions"`
}

// AgentTriggerPerformance rendimiento de un trigger con todas sus versiones: oportunidades cerradas en la ventana y su
// ultimo backtest. El id y los tags son los de la version actual
type AgentTriggerPerformance struct {
	IDTrigger     string                 `json:"idTrigger" description:"Version actual (la que no esta borrada o, si todas lo estan, la mas reciente)"`
	TagTrigger    string                 `json:"tagTrigger"`
	TagAsset      string                 `json:"tagAsset"`
	TagAction     string                 `json:"tagAction"`
	Versions      int                    `json:"versions" description:"Versiones del trigger (1 si nunca se edito)"`
	Opportunities AgentOpportunityCounts `json:"opportunities"`
	Wins          int                    `json:"wins" description:"Cerradas con resultado mayor a 0"`
	Losses        int                    `json:"losses" description:"Cerradas con resultado menor a 0"`
	AvgReturnPct  *float64               `json:"avgReturnPct" description:"Resultado promedio en % desde el precio de activacion, null si ninguna tiene precios"`
	CancelReasons map[string]int         `json:"cancelReasons"`
	Backtest      *AgentBacktestSummary  `json:"backtest" description:"null si ninguna version tiene backtests exitosos"`
}

// triggerChains raiz de cada version, version actual de cada raiz y cuantas versiones tiene
type triggerChains struct {
	rootOf   map[primitive.ObjectID]primitive.ObjectID
	current  map[primitive.ObjectID]AgentTriggerVersion
	versions map[primitive.ObjectID]int
}

// newTriggerChains agrupa las versiones por su raiz. La version actual es la que no esta borrada; si todas lo estan,
// la mas reciente
func newTriggerChains(versions []AgentTriggerVersion) triggerChains {
	chains := triggerChains{
		rootOf:   map[primitive.ObjectID]primitive.ObjectID{},
		current:  map[primitive.ObjectID]AgentTriggerVersion{},
		versions: map[primitive.ObjectID]int{},
	}
	for _, version := range versions {
		if _, seen := chains.rootOf[version.ID]; seen {
			continue
		}
		root := version.ID
		if version.IdReferenceRoot != nil {
			root = *version.IdReferenceRoot
		}
		chains.rootOf[version.ID] = root
		chains.versions[root]++

		current, ok := chains.current[root]
		if !ok || isNewerTriggerVersion(version, current) {
			chains.current[root] = version
		}
	}
	return chains
}

// isNewerTriggerVersion true si candidate es mas actual que current: la no borrada gana, si no la mas reciente
func isNewerTriggerVersion(candidate AgentTriggerVersion, current AgentTriggerVersion) bool {
	if candidate.LogicalDelete != current.LogicalDelete {
		return !candidate.LogicalDelete
	}
	return candidate.CreatedDate.After(current.CreatedDate)
}

// root raiz de la version; un trigger sin versiones conocidas es su propia raiz
func (c triggerChains) root(idTrigger primitive.ObjectID) primitive.ObjectID {
	if root, ok := c.rootOf[idTrigger]; ok {
		return root
	}
	return idTrigger
}

// isNewerBacktest true si candidate termino despues que current (un backtest sin fecha de fin es el mas antiguo)
func isNewerBacktest(candidate AgentBacktestRow, current AgentBacktestRow) bool {
	if candidate.FinishedAt == nil {
		return false
	}
	return current.FinishedAt == nil || candidate.FinishedAt.After(*current.FinishedAt)
}

// NewAgentTriggerPerformances agrupa las oportunidades cerradas por trigger, sumando todas sus versiones (versions),
// y les agrega el backtest mas reciente de cualquiera de ellas. Los triggers con mas oportunidades van primero; los que
// solo tienen backtest van al final
func NewAgentTriggerPerformances(outcomes []AgentOpportunityOutcome, backtests []AgentBacktestRow, versions []AgentTriggerVersion) []AgentTriggerPerformance {
	chains := newTriggerChains(versions)
	byRoot := map[primitive.ObjectID]*AgentTriggerPerformance{}
	returnSums := map[primitive.ObjectID]float64{}
	returnCounts := map[primitive.ObjectID]int{}

	// get rendimiento de la raiz: id y tags de la version actual si se conoce, si no los del registro
	get := func(idTrigger primitive.ObjectID, tagTrigger string, tagAsset string, tagAction string) (primitive.ObjectID, *AgentTriggerPerformance) {
		root := chains.root(idTrigger)
		if performance, ok := byRoot[root]; ok {
			return root, performance
		}
		performance := &AgentTriggerPerformance{
			IDTrigger: idTrigger.Hex(), TagTrigger: tagTrigger, TagAsset: tagAsset, TagAction: tagAction,
			Versions: max(chains.versions[root], 1), CancelReasons: map[string]int{},
		}
		if current, ok := chains.current[root]; ok {
			performance.IDTrigger = current.ID.Hex()
			performance.TagTrigger = current.Tag
			performance.TagAsset = current.TagAsset
			performance.TagAction = current.TagAction
		}
		byRoot[root] = performance
		return root, performance
	}

	for _, outcome := range outcomes {
		root, performance := get(outcome.IDTrigger, outcome.TagTrigger, outcome.TagAsset, outcome.TagAction)
		switch outcome.TagStatus {
		case cmm.OpportunityStatusFinished.Tag:
			performance.Opportunities.Finished++
		case cmm.OpportunityStatusExpired.Tag:
			performance.Opportunities.Expired++
		case cmm.OpportunityStatusCanceled.Tag:
			performance.Opportunities.Canceled++
			if outcome.TagCancelReason != nil {
				performance.CancelReasons[*outcome.TagCancelReason]++
			}
		}

		// Cada oportunidad usa la accion con la que se creo (una version puede haber cambiado la accion)
		returnPct, ok := opportunityReturnPct(outcome)
		if !ok {
			continue
		}
		returnSums[root] += returnPct
		returnCounts[root]++
		if returnPct > 0 {
			performance.Wins++
		}
		if returnPct < 0 {
			performance.Losses++
		}
	}

	for root, count := range returnCounts {
		avg := roundTo(returnSums[root]/float64(count), 2)
		byRoot[root].AvgReturnPct = &avg
	}

	latestBacktest := map[primitive.ObjectID]AgentBacktestRow{}
	for _, row := range backtests {
		if row.Results == nil {
			continue
		}
		root, _ := get(row.IDTrigger, row.TagTrigger, row.TagAsset, row.TagAction)
		if latest, ok := latestBacktest[root]; !ok || isNewerBacktest(row, latest) {
			latestBacktest[root] = row
		}
	}
	for root, row := range latestBacktest {
		byRoot[root].Backtest = &AgentBacktestSummary{
			IDTrigger:      row.IDTrigger.Hex(),
			Timeframe:      row.TagCandlestickTimeframe,
			FirstBarAt:     row.DatasetFirstBarAt,
			LastBarAt:      row.DatasetLastBarAt,
			FinishedAt:     row.FinishedAt,
			TriggerOnly:    NewAgentBacktestMetrics(row.Results.TriggerOnly),
			WithConditions: NewAgentBacktestMetrics(row.Results.WithConditions),
		}
	}

	result := make([]AgentTriggerPerformance, 0, len(byRoot))
	for _, performance := range byRoot {
		result = append(result, *performance)
	}
	sort.Slice(result, func(i, j int) bool {
		totalI, totalJ := result[i].Opportunities.total(), result[j].Opportunities.total()
		if totalI != totalJ {
			return totalI > totalJ
		}
		return result[i].TagTrigger < result[j].TagTrigger
	})
	return result
}

func (c AgentOpportunityCounts) total() int {
	return c.Finished + c.Expired + c.Canceled
}

// opportunityReturnPct resultado en % de la oportunidad desde el precio de activacion hasta el de cierre, segun el
// sentido de la accion (en las de venta gana si el precio baja). false si le falta algun precio o la accion no tiene
// sentido conocido (cmm.ActionIsLong)
func opportunityReturnPct(outcome AgentOpportunityOutcome) (float64, bool) {
	if outcome.PriceActiveOpportunity == nil || outcome.PriceAchieved == nil || *outcome.PriceActiveOpportunity == 0 {
		return 0, false
	}
	isLong, known := cmm.ActionIsLong[outcome.TagAction]
	if !known {
		return 0, false
	}
	change := (*outcome.PriceAchieved - *outcome.PriceActiveOpportunity) / *outcome.PriceActiveOpportunity * 100
	if !isLong {
		return -change, true
	}
	return change, true
}

// NewAgentBacktestMetrics metricas principales de una variante del backtest
func NewAgentBacktestMetrics(metrics BacktestMetrics) AgentBacktestMetrics {
	return AgentBacktestMetrics{
		TradeCount:    metrics.TradeCount,
		HitRate:       metrics.HitRate,
		ExpectancyPct: metrics.ExpectancyPct,
		AverageR:      metrics.AverageR,
		MaxDrawdownR:  metrics.MaxDrawdownR,
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// Historial: tesis, corridas y propuestas anteriores, con el motivo de los rechazos

// AgentHistoryThesis tesis de la cola
type AgentHistoryThesis struct {
	ID          string    `json:"id"`
	Thesis      string    `json:"thesis"`
	Rationale   string    `json:"rationale"`
	ProposedBy  string    `json:"proposedBy"`
	Origin      string    `json:"origin" description:"Privilegio del dueño: SUPER_USER o AGENT"`
	TagAsset    string    `json:"tagAsset"`
	TagAction   string    `json:"tagAction"`
	TagStatus   string    `json:"tagStatus"`
	CreatedDate time.Time `json:"createdDate"`
}

// AgentHistoryReview revision del super usuario de lo que creo una corrida
type AgentHistoryReview struct {
	Entity   string `json:"entity"`
	IDEntity string `json:"idEntity"`
	Decision string `json:"decision"`
	Comment  string `json:"comment"`
}

// AgentHistoryRun corrida de los agentes sobre una tesis, sin los pasos
type AgentHistoryRun struct {
	ID           string               `json:"id"`
	IDThesis     string               `json:"idThesis"`
	TagAsset     string               `json:"tagAsset"`
	TagAction    string               `json:"tagAction"`
	TagStatus    string               `json:"tagStatus"`
	Error        *string              `json:"error"`
	IDConditions []string             `json:"idConditions"`
	IDTrigger    *string              `json:"idTrigger"`
	Reviews      []AgentHistoryReview `json:"reviews"`
	StartedAt    time.Time            `json:"startedAt"`
}

// AgentHistoryProposal propuesta de los agentes que no es una tesis
type AgentHistoryProposal struct {
	ID            string    `json:"id"`
	TagType       string    `json:"tagType"`
	ProposedBy    string    `json:"proposedBy"`
	Title         string    `json:"title"`
	Rationale     string    `json:"rationale"`
	IDCondition   *string   `json:"idCondition"`
	TagStatus     string    `json:"tagStatus"`
	ReviewComment *string   `json:"reviewComment"`
	CreatedDate   time.Time `json:"createdDate"`
}

// AgentHistoryInstruction instruccion o idea pendiente del super usuario para la empresa
type AgentHistoryInstruction struct {
	ID          string    `json:"id"`
	Instruction string    `json:"instruction"`
	CreatedDate time.Time `json:"createdDate"`
}

// AgentHistory historial de la empresa de agentes en la ventana, lo mas reciente primero. Instructions son las
// instrucciones pendientes del super usuario (las mas antiguas primero) y nunca se recortan
type AgentHistory struct {
	Theses       []AgentHistoryThesis      `json:"theses"`
	Runs         []AgentHistoryRun         `json:"runs"`
	Proposals    []AgentHistoryProposal    `json:"proposals"`
	Instructions []AgentHistoryInstruction `json:"instructions"`
}

// NewAgentHistoryInstructions instrucciones pendientes compactas para el snapshot, en el orden en que llegan
func NewAgentHistoryInstructions(instructions []AgentInstructionsModelType) []AgentHistoryInstruction {
	result := make([]AgentHistoryInstruction, 0, len(instructions))
	for _, instruction := range instructions {
		result = append(result, AgentHistoryInstruction{
			ID:          instruction.ID.Hex(),
			Instruction: instruction.Instruction,
			CreatedDate: instruction.CreatedDate,
		})
	}
	return result
}

// NewAgentHistoryThesis tesis compacta para el snapshot
func NewAgentHistoryThesis(thesis AgentThesesModelType) AgentHistoryThesis {
	return AgentHistoryThesis{
		ID:          thesis.ID.Hex(),
		Thesis:      truncateText(thesis.Thesis, AgentSnapshotTextMax),
		Rationale:   truncateText(thesis.Rationale, AgentSnapshotTextMax),
		ProposedBy:  thesis.ProposedBy,
		Origin:      thesis.TagTypePrivilege,
		TagAsset:    thesis.TagAsset,
		TagAction:   thesis.TagAction,
		TagStatus:   thesis.TagStatus,
		CreatedDate: thesis.CreatedDate,
	}
}

// NewAgentHistoryRun corrida compacta para el snapshot: sin los pasos de los agentes
func NewAgentHistoryRun(run AgentRunsModelType) AgentHistoryRun {
	history := AgentHistoryRun{
		ID:           run.ID.Hex(),
		IDThesis:     run.IDThesis.Hex(),
		TagAsset:     run.TagAsset,
		TagAction:    run.TagAction,
		TagStatus:    run.TagStatus,
		IDConditions: make([]string, 0, len(run.IDConditions)),
		Reviews:      make([]AgentHistoryReview, 0, len(run.Reviews)),
		StartedAt:    run.StartedAt,
	}
	if run.Error != nil {
		message := truncateText(*run.Error, AgentSnapshotErrorMax)
		history.Error = &message
	}
	for _, id := range run.IDConditions {
		history.IDConditions = append(history.IDConditions, id.Hex())
	}
	if run.IDTrigger != nil {
		idTrigger := run.IDTrigger.Hex()
		history.IDTrigger = &idTrigger
	}
	for _, review := range run.Reviews {
		history.Reviews = append(history.Reviews, AgentHistoryReview{
			Entity:   review.Entity,
			IDEntity: review.IDEntity.Hex(),
			Decision: review.Decision,
			Comment:  truncateText(review.Comment, AgentSnapshotTextMax),
		})
	}
	return history
}

// NewAgentHistoryProposal propuesta compacta para el snapshot: sin payload, evidencia ni spec
func NewAgentHistoryProposal(proposal AgentProposalsModelType) AgentHistoryProposal {
	history := AgentHistoryProposal{
		ID:          proposal.ID.Hex(),
		TagType:     proposal.TagType,
		ProposedBy:  proposal.ProposedBy,
		Title:       proposal.Title,
		Rationale:   truncateText(proposal.Rationale, AgentSnapshotTextMax),
		TagStatus:   proposal.TagStatus,
		CreatedDate: proposal.CreatedDate,
	}
	if proposal.IDCondition != nil {
		idCondition := proposal.IDCondition.Hex()
		history.IDCondition = &idCondition
	}
	if proposal.ReviewComment != nil {
		comment := truncateText(*proposal.ReviewComment, AgentSnapshotTextMax)
		history.ReviewComment = &comment
	}
	return history
}

// NewAgentHistory historial compacto del snapshot, en el orden en que llegan (lo mas reciente primero)
func NewAgentHistory(theses []AgentThesesModelType, runs []AgentRunsModelType, proposals []AgentProposalsModelType) AgentHistory {
	history := AgentHistory{
		Theses:    make([]AgentHistoryThesis, 0, len(theses)),
		Runs:      make([]AgentHistoryRun, 0, len(runs)),
		Proposals: make([]AgentHistoryProposal, 0, len(proposals)),
		// El controller agrega las instrucciones pendientes
		Instructions: []AgentHistoryInstruction{},
	}
	for _, thesis := range theses {
		history.Theses = append(history.Theses, NewAgentHistoryThesis(thesis))
	}
	for _, run := range runs {
		history.Runs = append(history.Runs, NewAgentHistoryRun(run))
	}
	for _, proposal := range proposals {
		history.Proposals = append(history.Proposals, NewAgentHistoryProposal(proposal))
	}
	return history
}

// roundTo redondea a decimals decimales
func roundTo(value float64, decimals int) float64 {
	factor := math.Pow(10, float64(decimals))
	return math.Round(value*factor) / factor
}

// truncateText corta el texto a max caracteres (runas, no bytes, para no partir tildes ni eñes)
func truncateText(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "..."
}
