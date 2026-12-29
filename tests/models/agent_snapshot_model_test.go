package models_test

import (
	"strings"
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

var snapshotNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// signalDay dia con una lectura correcta: value medido el dia daysAgo (as_of del proveedor ese mismo dia)
func signalDay(idCondition primitive.ObjectID, daysAgo int, value float64, accepted bool) models.AgentSignalDay {
	day := snapshotNow.AddDate(0, 0, -daysAgo).Truncate(24 * time.Hour)
	executedAt := day.Add(10 * time.Hour)
	asOf := day
	acceptedCount := 0
	if accepted {
		acceptedCount = 1
	}
	return models.AgentSignalDay{
		IDCondition: idCondition, Day: day, Evaluations: 1, AcceptedCount: acceptedCount,
		LastExecutedAt: executedAt, LastEvaluated: true,
		LastReading: &models.AgentSignalReading{ExecutedAt: executedAt, Value: value, AsOf: &asOf, Accepted: accepted},
	}
}

func requireFloat(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, se esperaba %v", name, want)
	}
	if *got != want {
		t.Errorf("%s = %v, se esperaba %v", name, *got, want)
	}
}

func TestNewAgentSignalSummary(t *testing.T) {
	t.Parallel()

	id := primitive.NewObjectID()
	// Desordenados a proposito: el constructor ordena por dia
	days := []models.AgentSignalDay{
		signalDay(id, 1, 30, true),
		signalDay(id, 31, 10, false),
		signalDay(id, 8, 20, false),
		signalDay(id, 2, 25, true),
		signalDay(id, 3, 15, false),
	}
	// Hoy: dos evaluaciones, la ultima fallo; la lectura correcta del dia sigue siendo la de hoy
	today := signalDay(id, 0, 40, true)
	today.Evaluations = 2
	today.Failures = 1
	today.LastEvaluated = false
	code := "PRHTTPE003"
	today.LastErrorTrackingCode = &code
	days = append(days, today)

	summary := models.NewAgentSignalSummary(id, "FNG-BELOW-25", days, snapshotNow)

	if summary.IDCondition != id.Hex() || summary.TagCondition != "FNG-BELOW-25" {
		t.Errorf("condicion = %s %s", summary.IDCondition, summary.TagCondition)
	}
	requireFloat(t, "value", summary.Value, 40)
	requireFloat(t, "value7d", summary.Value7d, 20)
	requireFloat(t, "value30d", summary.Value30d, 10)
	requireFloat(t, "min", summary.Min, 10)
	requireFloat(t, "max", summary.Max, 40)
	if !summary.Accepted {
		t.Error("accepted = false, la ultima lectura se cumplio")
	}
	// Racha: hoy, ayer y antier se cumplieron; hace 3 dias no
	if want := snapshotNow.AddDate(0, 0, -2).Truncate(24 * time.Hour).Add(10 * time.Hour); summary.StateSince == nil || !summary.StateSince.Equal(want) {
		t.Errorf("stateSince = %v, se esperaba %v", summary.StateSince, want)
	}
	// 6 lecturas correctas de 7 evaluaciones, 3 cumplidas
	if summary.Evaluations != 7 || summary.Failures != 1 {
		t.Errorf("evaluaciones = %d fallas = %d", summary.Evaluations, summary.Failures)
	}
	requireFloat(t, "acceptedPct", summary.AcceptedPct, 50)
	if summary.LastErrorCode == nil || *summary.LastErrorCode != code {
		t.Errorf("lastErrorCode = %v, se esperaba %s", summary.LastErrorCode, code)
	}
}

func TestNewAgentSignalSummaryUsesProviderDate(t *testing.T) {
	t.Parallel()

	// Serie mensual: el cron la lee hoy pero el dato es de hace 40 dias, asi que ya es el valor de hace 7 y 30 dias
	id := primitive.NewObjectID()
	day := signalDay(id, 0, 4.33, false)
	asOf := snapshotNow.AddDate(0, 0, -40)
	day.LastReading.AsOf = &asOf

	summary := models.NewAgentSignalSummary(id, "FED-FUNDS", []models.AgentSignalDay{day}, snapshotNow)

	if summary.AsOf == nil || !summary.AsOf.Equal(asOf) {
		t.Errorf("asOf = %v, se esperaba la fecha del proveedor %v", summary.AsOf, asOf)
	}
	requireFloat(t, "value7d", summary.Value7d, 4.33)
	requireFloat(t, "value30d", summary.Value30d, 4.33)
	if summary.LastErrorCode != nil {
		t.Errorf("lastErrorCode = %v, la ultima evaluacion fue correcta", *summary.LastErrorCode)
	}
}

func TestNewAgentSignalSummaryWithoutReadings(t *testing.T) {
	t.Parallel()

	id := primitive.NewObjectID()
	code := "PRHTTPE001"
	failed := models.AgentSignalDay{
		IDCondition: id, Day: snapshotNow.Truncate(24 * time.Hour), Evaluations: 3, Failures: 3,
		LastExecutedAt: snapshotNow, LastErrorTrackingCode: &code,
	}

	empty := models.NewAgentSignalSummary(id, "SIN-DATOS", nil, snapshotNow)
	if empty.Value != nil || empty.AcceptedPct != nil || empty.LastExecutedAt != nil || empty.StateSince != nil {
		t.Errorf("sin evaluaciones = %+v, se esperaban nulls", empty)
	}

	onlyFailures := models.NewAgentSignalSummary(id, "FALLA", []models.AgentSignalDay{failed}, snapshotNow)
	if onlyFailures.Value != nil || onlyFailures.AcceptedPct != nil {
		t.Errorf("solo fallas: value = %v acceptedPct = %v, se esperaban nulls", onlyFailures.Value, onlyFailures.AcceptedPct)
	}
	if onlyFailures.Failures != 3 || onlyFailures.LastErrorCode == nil || *onlyFailures.LastErrorCode != code {
		t.Errorf("solo fallas: failures = %d lastErrorCode = %v", onlyFailures.Failures, onlyFailures.LastErrorCode)
	}
}

func TestNewAgentSignalSummaries(t *testing.T) {
	t.Parallel()

	idB, idA, idNone := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	conditions := map[primitive.ObjectID]string{idB: "B-TAG", idA: "A-TAG", idNone: "C-TAG"}
	days := []models.AgentSignalDay{signalDay(idA, 1, 1, true), signalDay(idB, 1, 2, false), signalDay(idA, 0, 3, true)}

	summaries := models.NewAgentSignalSummaries(conditions, days, snapshotNow)

	if len(summaries) != 3 {
		t.Fatalf("len = %d, se esperaban 3 (tambien la condicion sin evaluaciones)", len(summaries))
	}
	for i, tag := range []string{"A-TAG", "B-TAG", "C-TAG"} {
		if summaries[i].TagCondition != tag {
			t.Errorf("summaries[%d] = %s, se esperaba %s", i, summaries[i].TagCondition, tag)
		}
	}
	requireFloat(t, "A value", summaries[0].Value, 3)
	if summaries[0].Evaluations != 2 || summaries[2].Evaluations != 0 {
		t.Errorf("evaluaciones A = %d C = %d", summaries[0].Evaluations, summaries[2].Evaluations)
	}
}

func price(value float64) *float64 { return &value }

func TestNewAgentTriggerPerformances(t *testing.T) {
	t.Parallel()

	buy, sell, backtestOnly := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	reason := "CANCEL-INVALIDATED"
	outcomes := []models.AgentOpportunityOutcome{
		// BUY: +10% y -5% -> promedio 2.5
		{IDTrigger: buy, TagTrigger: "BTC-BUY", TagAsset: "BTC", TagAction: cmm.ActionTagBuy, TagStatus: cmm.OpportunityStatusFinished.Tag, PriceActiveOpportunity: price(100), PriceAchieved: price(110)},
		{IDTrigger: buy, TagTrigger: "BTC-BUY", TagAsset: "BTC", TagAction: cmm.ActionTagBuy, TagStatus: cmm.OpportunityStatusCanceled.Tag, PriceActiveOpportunity: price(100), PriceAchieved: price(95), TagCancelReason: &reason},
		// Expirada sin activarse: cuenta pero no tiene resultado
		{IDTrigger: buy, TagTrigger: "BTC-BUY", TagAsset: "BTC", TagAction: cmm.ActionTagBuy, TagStatus: cmm.OpportunityStatusExpired.Tag},
		// SELL: el precio baja 20% -> +20%
		{IDTrigger: sell, TagTrigger: "ETH-SELL", TagAsset: "ETH", TagAction: cmm.ActionTagSell, TagStatus: cmm.OpportunityStatusFinished.Tag, PriceActiveOpportunity: price(50), PriceAchieved: price(40)},
	}
	hitRate := 0.4
	finishedAt := snapshotNow.AddDate(0, 0, -3)
	backtests := []models.AgentBacktestRow{
		{IDTrigger: sell, TagTrigger: "ETH-SELL", TagCandlestickTimeframe: "1-DAY", FinishedAt: &finishedAt,
			Results: &models.BacktestResults{TriggerOnly: models.BacktestMetrics{TradeCount: 25, HitRate: &hitRate}, WithConditions: models.BacktestMetrics{TradeCount: 10}}},
		{IDTrigger: backtestOnly, TagTrigger: "SOL-BUY", TagAsset: "SOL", TagAction: cmm.ActionTagBuy,
			Results: &models.BacktestResults{TriggerOnly: models.BacktestMetrics{TradeCount: 5}}},
		// Sin resultados: se ignora
		{IDTrigger: primitive.NewObjectID(), TagTrigger: "SIN-RESULTADOS"},
	}

	performances := models.NewAgentTriggerPerformances(outcomes, backtests, nil)

	if len(performances) != 3 {
		t.Fatalf("len = %d, se esperaban 3: %+v", len(performances), performances)
	}
	for i, tag := range []string{"BTC-BUY", "ETH-SELL", "SOL-BUY"} {
		if performances[i].TagTrigger != tag {
			t.Errorf("performances[%d] = %s, se esperaba %s (mas oportunidades primero)", i, performances[i].TagTrigger, tag)
		}
	}

	btc := performances[0]
	if btc.Opportunities != (models.AgentOpportunityCounts{Finished: 1, Expired: 1, Canceled: 1}) {
		t.Errorf("oportunidades BTC = %+v", btc.Opportunities)
	}
	if btc.Wins != 1 || btc.Losses != 1 || btc.CancelReasons[reason] != 1 || btc.Backtest != nil {
		t.Errorf("BTC = %+v", btc)
	}
	requireFloat(t, "BTC avgReturnPct", btc.AvgReturnPct, 2.5)

	eth := performances[1]
	requireFloat(t, "ETH avgReturnPct", eth.AvgReturnPct, 20)
	if eth.Backtest == nil || eth.Backtest.Timeframe != "1-DAY" || eth.Backtest.TriggerOnly.TradeCount != 25 || eth.Backtest.WithConditions.TradeCount != 10 {
		t.Fatalf("backtest ETH = %+v", eth.Backtest)
	}
	requireFloat(t, "ETH hitRate", eth.Backtest.TriggerOnly.HitRate, 0.4)

	sol := performances[2]
	if sol.AvgReturnPct != nil || sol.Backtest == nil || sol.TagAsset != "SOL" || sol.CancelReasons == nil {
		t.Errorf("SOL (solo backtest) = %+v", sol)
	}
}

func TestNewAgentHistory(t *testing.T) {
	t.Parallel()

	idTrigger := primitive.NewObjectID()
	idCondition := primitive.NewObjectID()
	runError := strings.Repeat("e", models.AgentSnapshotErrorMax+50)
	comment := strings.Repeat("ñ", models.AgentSnapshotTextMax+1)

	thesis := models.AgentThesesModelType{ID: primitive.NewObjectID(), Thesis: "BTC en miedo extremo", Rationale: strings.Repeat("á", 700), ProposedBy: "MACRO", TagStatus: cmm.AgentThesisStatusPending.Tag}
	thesis.TagTypePrivilege = cmm.UserPrivilegeAgent.Tag
	run := models.AgentRunsModelType{
		ID: primitive.NewObjectID(), IDThesis: thesis.ID, TagStatus: cmm.AgentRunStatusSuccess.Tag, Error: &runError,
		IDConditions: []primitive.ObjectID{idCondition}, IDTrigger: &idTrigger,
		Reviews: []models.AgentRunReview{{Entity: models.AgentRunReviewEntityTrigger, IDEntity: idTrigger, Decision: "REJECT", Comment: comment}},
	}
	proposal := models.AgentProposalsModelType{ID: primitive.NewObjectID(), TagType: cmm.AgentProposalTypeConditionRetire.Tag, Title: "Retirar", IDCondition: &idCondition, ReviewComment: &comment}

	history := models.NewAgentHistory([]models.AgentThesesModelType{thesis}, []models.AgentRunsModelType{run}, []models.AgentProposalsModelType{proposal})

	gotThesis := history.Theses[0]
	if gotThesis.Origin != cmm.UserPrivilegeAgent.Tag || gotThesis.Thesis != thesis.Thesis {
		t.Errorf("tesis = %+v", gotThesis)
	}
	// Corte por caracteres: 600 tildes + "..."
	if want := strings.Repeat("á", models.AgentSnapshotTextMax) + "..."; gotThesis.Rationale != want {
		t.Errorf("rationale con %d runas, se esperaban %d", len([]rune(gotThesis.Rationale)), len([]rune(want)))
	}

	gotRun := history.Runs[0]
	if gotRun.IDTrigger == nil || *gotRun.IDTrigger != idTrigger.Hex() || len(gotRun.IDConditions) != 1 || gotRun.IDConditions[0] != idCondition.Hex() {
		t.Errorf("corrida = %+v", gotRun)
	}
	if gotRun.Error == nil || len([]rune(*gotRun.Error)) != models.AgentSnapshotErrorMax+3 {
		t.Errorf("error de la corrida sin recortar a %d", models.AgentSnapshotErrorMax)
	}
	if len(gotRun.Reviews) != 1 || gotRun.Reviews[0].Decision != "REJECT" || gotRun.Reviews[0].IDEntity != idTrigger.Hex() || !strings.HasSuffix(gotRun.Reviews[0].Comment, "...") {
		t.Errorf("revisiones = %+v", gotRun.Reviews)
	}

	gotProposal := history.Proposals[0]
	if gotProposal.IDCondition == nil || *gotProposal.IDCondition != idCondition.Hex() || gotProposal.ReviewComment == nil || !strings.HasSuffix(*gotProposal.ReviewComment, "...") {
		t.Errorf("propuesta = %+v", gotProposal)
	}

	// Sin trigger ni error ni revisiones: nulls y listas vacias (no null en el JSON)
	empty := models.NewAgentHistory(nil, []models.AgentRunsModelType{{ID: primitive.NewObjectID()}}, nil)
	if empty.Theses == nil || empty.Proposals == nil || empty.Runs[0].IDTrigger != nil || empty.Runs[0].Error != nil || empty.Runs[0].Reviews == nil || empty.Runs[0].IDConditions == nil {
		t.Errorf("historial vacio = %+v", empty)
	}
}

func TestNewAgentTriggerPerformancesActionDirection(t *testing.T) {
	t.Parallel()

	// El resultado depende del sentido de la accion (cmm.ActionIsLong), no solo de BUY y SELL. El precio sube 10%
	tests := []struct {
		tagAction string
		want      *float64
	}{
		{cmm.ActionTagAccumulation, price(10)},
		{cmm.ActionTagDca, price(10)},
		{cmm.ActionTagPut, price(-10)},
		{cmm.ActionTagToTheHell, price(-10)},
		{"HOLD", nil},
	}

	for _, tt := range tests {
		t.Run(tt.tagAction, func(t *testing.T) {
			t.Parallel()

			outcome := models.AgentOpportunityOutcome{
				IDTrigger: primitive.NewObjectID(), TagTrigger: "T", TagAction: tt.tagAction, TagStatus: cmm.OpportunityStatusFinished.Tag,
				PriceActiveOpportunity: price(100), PriceAchieved: price(110),
			}
			performances := models.NewAgentTriggerPerformances([]models.AgentOpportunityOutcome{outcome}, nil, nil)

			got := performances[0].AvgReturnPct
			if tt.want == nil {
				if got != nil || performances[0].Wins+performances[0].Losses != 0 {
					t.Errorf("accion sin sentido: avgReturnPct = %v wins+losses = %d, se esperaba null y 0", got, performances[0].Wins+performances[0].Losses)
				}
				return
			}
			requireFloat(t, "avgReturnPct", got, *tt.want)
		})
	}
}

func TestNewAgentTriggerPerformancesGroupsVersions(t *testing.T) {
	t.Parallel()

	// BTC-RSI editado dos veces: raiz y v2 borradas, v3 actual. Sus oportunidades y backtests se suman en uno solo
	root, v2, v3 := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	created := func(day int) time.Time { return time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC) }
	versions := []models.AgentTriggerVersion{
		{ID: v3, IdReferenceRoot: &root, Tag: "BTC-RSI", TagAsset: "BTC", TagAction: cmm.ActionTagAccumulation, CreatedDate: created(10)},
		{ID: root, Tag: "BTC-RSI-OLD", TagAsset: "BTC", TagAction: cmm.ActionTagBuy, LogicalDelete: true, CreatedDate: created(1)},
		{ID: v2, IdReferenceRoot: &root, Tag: "BTC-RSI", TagAsset: "BTC", TagAction: cmm.ActionTagAccumulation, LogicalDelete: true, CreatedDate: created(5)},
		// Repetida (el servicio puede traerla dos veces): no cuenta como otra version
		{ID: v2, IdReferenceRoot: &root, LogicalDelete: true, CreatedDate: created(5)},
	}

	outcomes := []models.AgentOpportunityOutcome{
		// La de la raiz se creo con BUY: +10%
		{IDTrigger: root, TagTrigger: "BTC-RSI-OLD", TagAction: cmm.ActionTagBuy, TagStatus: cmm.OpportunityStatusFinished.Tag, PriceActiveOpportunity: price(100), PriceAchieved: price(110)},
		{IDTrigger: v2, TagTrigger: "BTC-RSI", TagAction: cmm.ActionTagAccumulation, TagStatus: cmm.OpportunityStatusExpired.Tag},
		// v3: -4%
		{IDTrigger: v3, TagTrigger: "BTC-RSI", TagAction: cmm.ActionTagAccumulation, TagStatus: cmm.OpportunityStatusFinished.Tag, PriceActiveOpportunity: price(100), PriceAchieved: price(96)},
	}

	day1, day5 := created(2), created(6)
	backtests := []models.AgentBacktestRow{
		{IDTrigger: root, FinishedAt: &day1, Results: &models.BacktestResults{TriggerOnly: models.BacktestMetrics{TradeCount: 1}}},
		{IDTrigger: v2, FinishedAt: &day5, Results: &models.BacktestResults{TriggerOnly: models.BacktestMetrics{TradeCount: 2}}},
		// Sin fecha de fin: es el mas antiguo aunque sea de la version actual
		{IDTrigger: v3, Results: &models.BacktestResults{TriggerOnly: models.BacktestMetrics{TradeCount: 3}}},
	}

	// Un trigger sin versiones conocidas queda con sus propios datos
	alone := primitive.NewObjectID()
	outcomes = append(outcomes, models.AgentOpportunityOutcome{IDTrigger: alone, TagTrigger: "ETH-DCA", TagAsset: "ETH", TagAction: cmm.ActionTagDca, TagStatus: cmm.OpportunityStatusExpired.Tag})

	performances := models.NewAgentTriggerPerformances(outcomes, backtests, versions)

	if len(performances) != 2 {
		t.Fatalf("len = %d, se esperaban 2 (las 3 versiones juntas y el trigger solo): %+v", len(performances), performances)
	}

	btc := performances[0]
	if btc.IDTrigger != v3.Hex() || btc.TagTrigger != "BTC-RSI" || btc.TagAction != cmm.ActionTagAccumulation || btc.Versions != 3 {
		t.Errorf("version actual = %s %s %s, versiones = %d; se esperaba v3 BTC-RSI ACCUMULATION con 3", btc.IDTrigger, btc.TagTrigger, btc.TagAction, btc.Versions)
	}
	if btc.Opportunities != (models.AgentOpportunityCounts{Finished: 2, Expired: 1}) || btc.Wins != 1 || btc.Losses != 1 {
		t.Errorf("oportunidades = %+v wins = %d losses = %d", btc.Opportunities, btc.Wins, btc.Losses)
	}
	requireFloat(t, "avgReturnPct", btc.AvgReturnPct, 3)
	if btc.Backtest == nil || btc.Backtest.IDTrigger != v2.Hex() || btc.Backtest.TriggerOnly.TradeCount != 2 {
		t.Errorf("backtest = %+v, se esperaba el de v2 (el que termino ultimo)", btc.Backtest)
	}

	eth := performances[1]
	if eth.IDTrigger != alone.Hex() || eth.TagTrigger != "ETH-DCA" || eth.Versions != 1 || eth.Backtest != nil {
		t.Errorf("trigger sin versiones = %+v", eth)
	}
}

func TestNewAgentTriggerPerformancesAllVersionsDeleted(t *testing.T) {
	t.Parallel()

	// Si todas las versiones estan borradas, la actual es la mas reciente
	root, v2 := primitive.NewObjectID(), primitive.NewObjectID()
	versions := []models.AgentTriggerVersion{
		{ID: root, Tag: "OLD", LogicalDelete: true, CreatedDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
		{ID: v2, IdReferenceRoot: &root, Tag: "NEW", LogicalDelete: true, CreatedDate: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)},
	}
	outcomes := []models.AgentOpportunityOutcome{{IDTrigger: root, TagTrigger: "OLD", TagStatus: cmm.OpportunityStatusExpired.Tag}}

	performances := models.NewAgentTriggerPerformances(outcomes, nil, versions)

	if len(performances) != 1 || performances[0].IDTrigger != v2.Hex() || performances[0].TagTrigger != "NEW" || performances[0].Versions != 2 {
		t.Errorf("rendimiento = %+v, se esperaba la version NEW con 2 versiones", performances)
	}
}

func TestNewAgentHistoryInstructions(t *testing.T) {
	t.Parallel()

	// El historial nace con la lista vacia (no null) y el controller agrega las pendientes en el orden recibido
	if history := models.NewAgentHistory(nil, nil, nil); history.Instructions == nil || len(history.Instructions) != 0 {
		t.Errorf("instrucciones = %v, se esperaba la lista vacia", history.Instructions)
	}

	first := models.AgentInstructionsModelType{ID: primitive.NewObjectID(), Instruction: "Revisar el oro", CreatedDate: snapshotNow.Add(-time.Hour)}
	second := models.AgentInstructionsModelType{ID: primitive.NewObjectID(), Instruction: "Mirar el petroleo", CreatedDate: snapshotNow}
	got := models.NewAgentHistoryInstructions([]models.AgentInstructionsModelType{first, second})
	if len(got) != 2 || got[0].ID != first.ID.Hex() || got[1].Instruction != second.Instruction || !got[0].CreatedDate.Equal(first.CreatedDate) {
		t.Errorf("instrucciones = %+v", got)
	}
}
