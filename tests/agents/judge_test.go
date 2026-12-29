package agents_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"c_trd/agents"
	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Ids del trigger que espera al juez y de su backtest
const (
	judgeIDTrigger  = "6ae86ce7b01de16516690020"
	judgeIDBacktest = "6ae86ce7b01de16516690021"
)

func objectID(t *testing.T, hex string) primitive.ObjectID {
	t.Helper()
	id, err := primitive.ObjectIDFromHex(hex)
	if err != nil {
		t.Fatalf("id %s: %v", hex, err)
	}
	return id
}

// outputMap salida de un agente como la guarda la corrida
func outputMap(t *testing.T, text string) map[string]any {
	t.Helper()
	object := strings.TrimSuffix(strings.TrimPrefix(text, "```json\n"), "\n```")
	out := map[string]any{}
	if err := json.Unmarshal([]byte(object), &out); err != nil {
		t.Fatalf("salida invalida: %v", err)
	}
	return out
}

// judgeRun corrida que creo el trigger: designer, Pine Author y composer aceptados, y los pasos extra
func judgeRun(t *testing.T, extra ...models.AgentRunStep) *models.AgentRunsModelType {
	t.Helper()
	idTrigger := objectID(t, judgeIDTrigger)
	steps := []models.AgentRunStep{
		{Agent: agents.AgentConditionDesigner, Attempt: 1, Output: outputMap(t, designerJSON()), Problems: []string{}},
		{Agent: agents.AgentPineAuthor, Attempt: 1, Output: outputMap(t, pineJSON()), Problems: []string{}},
		{Agent: agents.AgentTriggerComposer, Attempt: 1, Output: outputMap(t, composerJSON("BTC-1D-FEAR")), Problems: []string{}},
	}
	return &models.AgentRunsModelType{
		ID: objectID(t, fakeIDRun), IDThesis: objectID(t, fakeIDThesis), Thesis: "BTC en miedo extremo con soporte semanal",
		IDAsset: objectID(t, fakeIDAsset), TagAsset: "BTC", Asset: "Bitcoin", IDAction: objectID(t, fakeIDAction), TagAction: "BUY",
		IDTrigger: &idTrigger, Steps: append(steps, extra...), IDConditions: []primitive.ObjectID{}, Reviews: []models.AgentRunReview{},
	}
}

// judgeBacktest corrida de backtest terminada: n operaciones TRIGGER_ONLY alternando +2R y -1R
func judgeBacktest(t *testing.T, status cmm.CatalogStatus, n int) *models.BacktestRunsModelType {
	t.Helper()
	trades := []models.BacktestTrade{}
	var total float64
	for i := range n {
		r := 2.0
		if i%2 == 1 {
			r = -1
		}
		total += r
		trades = append(trades, closedTrade(cmm.BacktestVariantTriggerOnly, r, i+1))
	}
	metrics := models.BacktestMetrics{TradeCount: n}
	if n > 0 {
		metrics.AverageR = f64(total / float64(n))
		metrics.MaxDrawdownR = f64(1)
	}
	return &models.BacktestRunsModelType{
		ID: objectID(t, judgeIDBacktest), IDTrigger: objectID(t, judgeIDTrigger), TagStatus: status.Tag,
		Results:    &models.BacktestResults{TriggerOnly: metrics, WithConditions: models.BacktestMetrics{}},
		Conditions: []models.BacktestRunCondition{}, Trades: trades,
	}
}

func judgeItem(t *testing.T, run *models.AgentRunsModelType, backtest *models.BacktestRunsModelType) models.AgentJudgeQueueItem {
	t.Helper()
	code := `//@version=6` + "\n" + `indicator("BTC") // {{ID_WEBHOOK}}`
	trigger := models.TriggersModelType{
		ID: objectID(t, judgeIDTrigger), Tag: "BTC-1D-FEAR", Name: "BTC pullback con miedo", TagAction: "BUY",
		TagCandlestickTimeframe: "1-DAY", MaxCandlestickQty: 30, PineCode: &code,
		TagStatus: cmm.GenericStatusPendingFinancialAgent.Tag,
	}
	return models.AgentJudgeQueueItem{Trigger: trigger, Run: run, Backtest: backtest}
}

func judgeJSON(decision string, score int, changes ...agents.RequiredChange) string {
	if changes == nil {
		changes = []agents.RequiredChange{}
	}
	out := agents.FinancialJudgeOutput{
		Decision: decision, Score: score, Summary: "Veredicto de prueba",
		Reasons:         []agents.JudgeReason{{Metric: "averageR", Value: "0.5", Impact: "POSITIVE", Comment: "edge"}},
		RequiredChanges: changes,
	}
	encoded, _ := json.Marshal(out)
	return string(encoded)
}

// fearCondition condicion existente que usa composerJSON
func fearCondition() map[string]any {
	return map[string]any{
		"id": fakeIDCondition, "tag": "FNG-BELOW-25", "callbackFunction": "FearAndGreedBelow", "intervalSeconds": 3600,
		"parametersCallback": map[string]any{"threshold": 25}, "tagStatus": cmm.GenericStatusPendingForApprove.Tag,
	}
}

func newJudgeRunner(t *testing.T, fake *fakeCtrd, llm *scriptedLLM) *agents.Runner {
	t.Helper()
	runner, _ := newRunner(t, fake, llm)
	runner.JudgeWait = 5 * time.Second
	runner.JudgePoll = 10 * time.Millisecond
	return runner
}

func judgeSteps(request agents.JudgeTriggerRequest) []string {
	steps := []string{}
	for _, step := range request.Steps {
		steps = append(steps, fmt.Sprintf("%s#%d:%d", step.Agent, step.Attempt, len(step.Problems)))
	}
	return steps
}

func requireOneJudgement(t *testing.T, fake *fakeCtrd) agents.JudgeTriggerRequest {
	t.Helper()
	if len(fake.judgements) != 1 {
		t.Fatalf("veredictos = %d, se esperaba 1: %+v", len(fake.judgements), fake.judgements)
	}
	return fake.judgements[0]
}

// Gates aprobados y el juez aprueba: el trigger pasa a la revision del super usuario con los numeros en el paso
func TestJudgeApproves(t *testing.T) {
	t.Parallel()

	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))}, {}}}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Financial Judge": {judgeJSON(cmm.AgentJudgeDecisionApproved, 80)},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	request := requireOneJudgement(t, fake)
	if request.IdTrigger != judgeIDTrigger || request.Decision != cmm.AgentJudgeDecisionApproved || request.IdNewTrigger != "" || request.Comment != "Veredicto de prueba" {
		t.Fatalf("veredicto = %+v", request)
	}
	if got := judgeSteps(request); strings.Join(got, ",") != "FINANCIAL_JUDGE#1:0" {
		t.Errorf("pasos = %v", got)
	}
	output := request.Steps[0].Output
	if output["decision"] != cmm.AgentJudgeDecisionApproved || output["idBacktestRun"] != judgeIDBacktest || output["gates"] == nil || output["metrics"] == nil {
		t.Errorf("salida del paso = %v, se esperaba el veredicto con gates y metricas", output)
	}

	// El juez recibe los numeros calculados en Go, no las operaciones
	input := llm.inputs["Financial Judge"][0]
	for _, want := range []string{`"closedTrades":12`, `"outOfSampleAverageR"`, `"name":"min_closed_trades"`, `"technicalBrief":"Pullback a EMA 50 en 1D"`, `"stopLossMethod":"2 ATR"`} {
		if !strings.Contains(input, want) {
			t.Errorf("la entrada del juez no tiene %s", want)
		}
	}
	if strings.Contains(input, `"rMultiple"`) {
		t.Error("la entrada del juez incluye las operaciones")
	}
}

// El juez aprueba con un gate fallido: el backend lo rechaza
func TestJudgeFailedGateOverridesApproval(t *testing.T) {
	t.Parallel()

	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusSuccess, 3))}, {}}}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Financial Judge": {judgeJSON(cmm.AgentJudgeDecisionApproved, 90)},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	request := requireOneJudgement(t, fake)
	if request.Decision != cmm.AgentJudgeDecisionRejected {
		t.Errorf("decision = %s, con 3 operaciones no se puede aprobar", request.Decision)
	}
}

// Backtest fallido: sin llamar al juez, el Pine Author (via el composer) corrige el trigger y se crea uno nuevo
func TestJudgeFailedBacktestReworksPine(t *testing.T) {
	t.Parallel()

	backtest := judgeBacktest(t, cmm.BacktestRunStatusFailed, 0)
	reason := "El interprete no ejecuto el pine_code"
	tracking := "BTPINE004"
	backtest.Error, backtest.ErrorTrackingCode = &reason, &tracking
	fake := &fakeCtrd{conditions: []map[string]any{fearCondition()}, judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), backtest)}, {}}}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Trigger Composer": {composerJSON("BTC-1D-FEAR-V2")},
		"Pine Author":      {pineJSON()},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	request := requireOneJudgement(t, fake)
	if request.Decision != cmm.AgentJudgeDecisionChangesRequested || request.IdNewTrigger != fakeIDTrigger {
		t.Fatalf("veredicto = %+v, se esperaba CHANGES_REQUESTED con el trigger nuevo", request)
	}
	if !strings.Contains(request.Comment, reason) {
		t.Errorf("comentario = %q, debe llevar el error del backtest", request.Comment)
	}
	// La numeracion sigue la de la corrida
	want := "FINANCIAL_JUDGE#1:0,PINE_AUTHOR#2:0,TRIGGER_COMPOSER#2:0"
	if got := judgeSteps(request); strings.Join(got, ",") != want {
		t.Errorf("pasos = %v, se esperaba %s", got, want)
	}
	if len(llm.inputs["Financial Judge"]) != 0 {
		t.Error("se llamo al juez con un backtest fallido")
	}
	for agent, inputs := range map[string][]string{"Trigger Composer": llm.inputs["Trigger Composer"], "Pine Author": llm.inputs["Pine Author"]} {
		if len(inputs) != 1 || !strings.Contains(inputs[0], `"judgeFeedback"`) || !strings.Contains(inputs[0], `"previousTrigger":"BTC-1D-FEAR"`) || !strings.Contains(inputs[0], tracking) {
			t.Errorf("%s no recibio el veredicto: %v", agent, inputs)
		}
	}
	if !strings.Contains(llm.inputs["Pine Author"][0], `"previousPineCode"`) {
		t.Error("el Pine Author no recibio el codigo anterior")
	}
	if len(fake.triggerBodies) != 1 || fake.triggerBodies[0]["tag"] != "BTC-1D-FEAR-V2" {
		t.Errorf("triggers creados = %v", fake.triggerBodies)
	}
	// Se volvio a consultar la cola por el trigger corregido
	if fake.judgeLists != 2 {
		t.Errorf("consultas a la cola = %d, se esperaban 2", fake.judgeLists)
	}
}

// Cambios pedidos al Condition Designer: crea la condicion y el veredicto la incluye
func TestJudgeChangesRequestedToDesigner(t *testing.T) {
	t.Parallel()

	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))}, {}}}
	change := agents.RequiredChange{TargetAgent: agents.AgentConditionDesigner, Change: "agregar una condicion de miedo extremo"}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Financial Judge":    {judgeJSON(cmm.AgentJudgeDecisionChangesRequested, 55, change)},
		"Condition Designer": {designerJSON()},
		"Trigger Composer":   {composerJSON("BTC-1D-FEAR-V2")},
		"Pine Author":        {pineJSON()},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	request := requireOneJudgement(t, fake)
	if request.Decision != cmm.AgentJudgeDecisionChangesRequested || request.IdNewTrigger != fakeIDTrigger {
		t.Fatalf("veredicto = %+v", request)
	}
	if len(request.Conditions) != 1 || request.Conditions[0] != fakeIDCondition {
		t.Errorf("condiciones = %v, se esperaba la creada al corregir", request.Conditions)
	}
	if !strings.Contains(llm.inputs["Condition Designer"][0], change.Change) {
		t.Error("el Condition Designer no recibio el cambio pedido")
	}
	want := "FINANCIAL_JUDGE#1:0,CONDITION_DESIGNER#2:0,PINE_AUTHOR#2:0,TRIGGER_COMPOSER#2:0"
	if got := judgeSteps(request); strings.Join(got, ",") != want {
		t.Errorf("pasos = %v, se esperaba %s", got, want)
	}
}

// Con el limite de correcciones ya hecho, un CHANGES_REQUESTED se rechaza sin llamar a los agentes
func TestJudgeReworkLimitRejects(t *testing.T) {
	t.Parallel()

	previous := func(attempt int) models.AgentRunStep {
		return models.AgentRunStep{Agent: agents.AgentFinancialJudge, Attempt: attempt, Output: map[string]any{"decision": cmm.AgentJudgeDecisionChangesRequested}, Problems: []string{}}
	}
	run := judgeRun(t, previous(1), previous(2))
	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, run, judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))}, {}}}
	change := agents.RequiredChange{TargetAgent: agents.AgentPineAuthor, Change: "stop a 2 ATR"}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Financial Judge": {judgeJSON(cmm.AgentJudgeDecisionChangesRequested, 50, change)},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	request := requireOneJudgement(t, fake)
	if request.Decision != cmm.AgentJudgeDecisionRejected || request.IdNewTrigger != "" {
		t.Errorf("veredicto = %+v, se esperaba REJECTED sin trigger nuevo", request)
	}
	if got := judgeSteps(request); strings.Join(got, ",") != "FINANCIAL_JUDGE#3:0" {
		t.Errorf("pasos = %v", got)
	}
	if !strings.Contains(llm.inputs["Financial Judge"][0], `"reworks":{"done":2,"max":2}`) {
		t.Error("el juez no recibio las correcciones hechas")
	}
}

// Si los agentes no logran corregir el trigger, se rechaza con el motivo
func TestJudgeFailedReworkRejects(t *testing.T) {
	t.Parallel()

	fake := &fakeCtrd{conditions: []map[string]any{fearCondition()}, judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))}, {}}}
	change := agents.RequiredChange{TargetAgent: agents.AgentTriggerComposer, Change: "maxCandlestickQty a 60"}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Financial Judge":  {judgeJSON(cmm.AgentJudgeDecisionChangesRequested, 55, change)},
		"Trigger Composer": {`{"status":"NEEDS_INPUT","questions":["que dataset uso?"]}`},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	request := requireOneJudgement(t, fake)
	if request.Decision != cmm.AgentJudgeDecisionRejected || request.IdNewTrigger != "" || !strings.Contains(request.Comment, "no lograron corregirlo") {
		t.Errorf("veredicto = %+v, se esperaba REJECTED con el motivo", request)
	}
	if got := judgeSteps(request); strings.Join(got, ",") != "FINANCIAL_JUDGE#1:0,TRIGGER_COMPOSER#2:0" {
		t.Errorf("pasos = %v", got)
	}
}

// Sin salida valida del juez el trigger sigue esperando: no se envia veredicto
func TestJudgeInvalidOutputKeepsPending(t *testing.T) {
	t.Parallel()

	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))}}}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{
		"Financial Judge": {"no tengo json", judgeJSON("MAYBE", 50), judgeJSON(cmm.AgentJudgeDecisionChangesRequested, 50)},
	}}
	runner := newJudgeRunner(t, fake, llm)

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	if len(fake.judgements) != 0 {
		t.Errorf("veredictos = %+v, no se esperaba ninguno", fake.judgements)
	}
	// El segundo intento recibe los problemas del primero
	if len(llm.inputs["Financial Judge"]) != 3 || !strings.Contains(llm.inputs["Financial Judge"][1], `"previousAttempt"`) {
		t.Errorf("intentos del juez = %d", len(llm.inputs["Financial Judge"]))
	}
}

// Backtest en cola: la fase lo espera hasta JudgeWait y lo deja para la siguiente corrida. Sin corrida o sin backtest
// tampoco se juzga
func TestJudgeWaitsAndSkips(t *testing.T) {
	t.Parallel()

	queued := judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusQueued, 0))
	withoutBacktest := judgeItem(t, judgeRun(t), nil)
	withoutBacktest.Trigger.ID = primitive.NewObjectID()
	withoutRun := judgeItem(t, nil, judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))
	withoutRun.Trigger.ID = primitive.NewObjectID()
	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{queued, withoutBacktest, withoutRun}}}
	llm := &scriptedLLM{inputs: map[string][]string{}, responses: map[string][]string{}}
	runner := newJudgeRunner(t, fake, llm)
	runner.JudgeWait = 50 * time.Millisecond

	testutil.RequireEmptyError(t, runner.Judge(context.Background()))

	if len(fake.judgements) != 0 || len(llm.inputs["Financial Judge"]) != 0 {
		t.Errorf("veredictos = %d y llamadas al juez = %d, no se esperaba ninguno", len(fake.judgements), len(llm.inputs["Financial Judge"]))
	}
	if fake.judgeLists < 2 {
		t.Errorf("consultas a la cola = %d, debia esperar el backtest en cola", fake.judgeLists)
	}
}

// Si Claude falla, la fase se detiene con el error
func TestJudgeClaudeFailureStops(t *testing.T) {
	t.Parallel()

	fake := &fakeCtrd{judgeQueues: [][]models.AgentJudgeQueueItem{{judgeItem(t, judgeRun(t), judgeBacktest(t, cmm.BacktestRunStatusSuccess, 12))}}}
	runner := newJudgeRunner(t, fake, &scriptedLLM{fail: true})

	testutil.RequireTrackingCode(t, runner.Judge(context.Background()), "AGTEST001")
	if len(fake.judgements) != 0 {
		t.Errorf("veredictos = %d, no se esperaba ninguno", len(fake.judgements))
	}
}
