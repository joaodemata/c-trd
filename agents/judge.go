package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	cmm "c_trd/common"
	"c_trd/models"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Fase del Financial Judge (agente 4). Corre despues de las tesis: toma los triggers que esperan al agente financiero
// (STATUS-PENDING-FINANCIAL-AGENT) cuyo backtest ya termino y decide:
//   - APPROVED: el trigger pasa a la revision del super usuario
//   - REJECTED: el trigger queda no aprobado con el resumen del juez como comentario
//   - CHANGES_REQUESTED: los agentes 1-3 corrigen el trigger con los cambios pedidos y crean uno nuevo, que espera su
//     backtest y otro veredicto. Con MaxJudgeReworks correcciones ya hechas se rechaza
//
// Un backtest fallido (el pine_code no corre) es un CHANGES_REQUESTED al Pine Author sin llamar al juez. Los triggers
// sin backtest (no hay dataset) o con el backtest en cola se quedan esperando a la siguiente corrida

const (
	// Tiempo maximo que la fase espera los backtests en cola (incluidos los de los triggers corregidos en la fase)
	DefaultJudgeWait = 15 * time.Minute
	// Cada cuanto se vuelve a consultar la cola mientras hay backtests en cola (el backtester corre cada minuto)
	defaultJudgePoll = 30 * time.Second
	// Largo maximo del comentario que se guarda como revision
	judgeCommentMaxRunes = 3500
	// Pasos que acepta PUT /operation/agent/judge_trigger
	judgeMaxSteps = 50
)

// judgeFeedback veredicto que reciben los agentes 1-3 al corregir un trigger
type judgeFeedback struct {
	PreviousTrigger  string           `json:"previousTrigger"`
	PreviousPineCode string           `json:"previousPineCode"`
	Summary          string           `json:"summary"`
	RequiredChanges  []RequiredChange `json:"requiredChanges"`
}

// judgeTrigger trigger como lo ve el juez
type judgeTrigger struct {
	Tag                  string `json:"tag"`
	Name                 string `json:"name"`
	Description          string `json:"description"`
	Action               string `json:"action"`
	CandlestickTimeframe string `json:"candlestickTimeframe"`
	MaxCandlestickQty    int    `json:"maxCandlestickQty"`
	PineCode             string `json:"pineCode"`
}

// judgeBacktest resultado del backtest que ve el juez (sin las operaciones)
type judgeBacktest struct {
	IdBacktestRun     string                        `json:"idBacktestRun"`
	DatasetFirstBarAt time.Time                     `json:"datasetFirstBarAt"`
	DatasetLastBarAt  time.Time                     `json:"datasetLastBarAt"`
	Settings          models.BacktestSettings       `json:"settings"`
	TriggerOnly       models.BacktestMetrics        `json:"triggerOnly"`
	WithConditions    models.BacktestMetrics        `json:"withConditions"`
	Conditions        []models.BacktestRunCondition `json:"conditions"`
}

type judgeReworks struct {
	Done int `json:"done"`
	Max  int `json:"max"`
}

// JudgeInput entrada del agente 4. Los numeros los calcula Go
type JudgeInput struct {
	Thesis          thesisInput        `json:"thesis"`
	Trigger         judgeTrigger       `json:"trigger"`
	Composer        map[string]any     `json:"composer"`
	RiskLogic       map[string]any     `json:"riskLogic"`
	Conditions      []conditionSummary `json:"conditions"`
	Backtest        judgeBacktest      `json:"backtest"`
	Metrics         JudgeMetrics       `json:"metrics"`
	Gates           []GateResult       `json:"gates"`
	Thresholds      JudgeThresholds    `json:"thresholds"`
	Reworks         judgeReworks       `json:"reworks"`
	PreviousAttempt *previousAttempt   `json:"previousAttempt,omitempty"`
}

func (r *Runner) judgeWait() time.Duration {
	if r.JudgeWait <= 0 {
		return DefaultJudgeWait
	}
	return r.JudgeWait
}

func (r *Runner) judgePoll() time.Duration {
	if r.JudgePoll <= 0 {
		return defaultJudgePoll
	}
	return r.JudgePoll
}

// Judge ejecuta la fase del juez. Solo un fallo de Claude o de c-trd la detiene; los triggers que no se juzgan siguen
// esperando a la siguiente corrida
func (r *Runner) Judge(ctx context.Context) *cmm.ErrorHandler {
	deadline := time.Now().Add(r.judgeWait())
	seen := map[primitive.ObjectID]bool{}
	var data agentContext
	loaded := false

	for {
		items, err := r.Client.ListJudgeQueue(ctx)
		if !err.IsEmtpy() {
			return err
		}

		waiting := 0
		reworked := false
		for _, item := range items {
			if seen[item.Trigger.ID] {
				continue
			}
			if item.Run == nil {
				seen[item.Trigger.ID] = true
				log.Printf("[AGENTS] Juez: el trigger %s no tiene corrida de los agentes, se omite", item.Trigger.Tag)
				continue
			}
			if item.Backtest == nil {
				seen[item.Trigger.ID] = true
				log.Printf("[AGENTS] Juez: el trigger %s no tiene backtest (falta el dataset de su asset y temporalidad)", item.Trigger.Tag)
				continue
			}
			if item.Backtest.TagStatus == cmm.BacktestRunStatusQueued.Tag || item.Backtest.TagStatus == cmm.BacktestRunStatusRunning.Tag {
				waiting++
				continue
			}

			seen[item.Trigger.ID] = true
			if !loaded {
				data, err = r.loadContext(ctx)
				if !err.IsEmtpy() {
					return err
				}
				loaded = true
			}

			created, fatal := r.judgeTrigger(ctx, item, &data)
			if !fatal.IsEmtpy() {
				return fatal
			}
			reworked = reworked || created
		}

		// Los triggers corregidos aparecen en la siguiente consulta con su backtest en cola
		if waiting == 0 && !reworked {
			return cmm.NewEmptyErrorHandler()
		}
		if !time.Now().Before(deadline) {
			log.Printf("[AGENTS] Juez: se acabo la espera con %d backtests en cola, se juzgan en la siguiente corrida", waiting)
			return cmm.NewEmptyErrorHandler()
		}

		select {
		case <-ctx.Done():
			return cmm.NewErrorHandler(ctx.Err(), "Se acabo el tiempo de la corrida esperando los backtests", cmm.LevelFatal, "AGJUDE001")
		case <-time.After(r.judgePoll()):
		}
	}
}

// judgeTrigger juzga un trigger con su backtest terminado y guarda el veredicto. created indica que se creo un trigger
// corregido. Si el juez no da una salida valida o c-trd no guarda el veredicto, el trigger sigue esperando
func (r *Runner) judgeTrigger(ctx context.Context, item models.AgentJudgeQueueItem, data *agentContext) (bool, *cmm.ErrorHandler) {
	run := *item.Run
	backtest := *item.Backtest
	reworks := countJudgeReworks(run.Steps)
	attempts := stepAttempts(run.Steps)

	var verdict FinancialJudgeOutput
	var steps []RunStep
	var metrics *JudgeMetrics
	var gates []GateResult
	if backtest.TagStatus == cmm.BacktestRunStatusFailed.Tag {
		verdict = failedBacktestVerdict(backtest)
		attempts[AgentFinancialJudge]++
		steps = []RunStep{{Agent: AgentFinancialJudge, Attempt: attempts[AgentFinancialJudge], Problems: []string{}}}
	} else {
		input := judgeInputFor(run, item.Trigger, backtest, *data, reworks)
		out, judgeSteps, ok, fatal := r.runFinancialJudge(ctx, input, attempts)
		if !fatal.IsEmtpy() {
			return false, fatal
		}
		if !ok {
			log.Printf("[AGENTS] Juez: sin salida valida para el trigger %s tras %d intentos, sigue esperando", item.Trigger.Tag, r.maxAttempts())
			return false, cmm.NewEmptyErrorHandler()
		}
		verdict = EnforceJudgeDecision(out, input.Gates)
		steps = judgeSteps
		metrics, gates = &input.Metrics, input.Gates
	}
	verdict = LimitJudgeReworks(verdict, reworks)
	// El paso aceptado guarda el veredicto final (con las reglas del backend) y los numeros con que se decidio
	steps[len(steps)-1].Output = judgeStepOutput(verdict, backtest, metrics, gates)

	request := JudgeTriggerRequest{
		IdTrigger: item.Trigger.ID.Hex(), Decision: verdict.Decision, Steps: steps,
		Comment: truncateRunes(verdict.Summary, judgeCommentMaxRunes),
	}

	created := false
	if verdict.Decision == cmm.AgentJudgeDecisionChangesRequested {
		idNewTrigger, idConditions, reworkSteps, problem, fatal := r.reworkTrigger(ctx, run, item.Trigger, verdict, data, attempts)
		if !fatal.IsEmtpy() {
			return false, fatal
		}
		request.Steps = append(request.Steps, reworkSteps...)
		request.Conditions = idConditions
		if idNewTrigger == "" {
			request.Decision = cmm.AgentJudgeDecisionRejected
			request.Comment = truncateRunes(verdict.Summary+" | Los agentes no lograron corregirlo: "+problem, judgeCommentMaxRunes)
		} else {
			request.IdNewTrigger = idNewTrigger
			created = true
		}
	}
	if len(request.Steps) > judgeMaxSteps {
		request.Steps = request.Steps[:judgeMaxSteps]
	}

	if err := r.Client.JudgeTrigger(ctx, request); !err.IsEmtpy() {
		log.Printf("[AGENTS] Juez: no se pudo guardar el veredicto del trigger %s (%s): %s", item.Trigger.Tag, err.TrackingCode, err.Message)
		if created {
			log.Printf("[AGENTS] Juez: el trigger corregido %s quedo sin corrida que apunte a el", request.IdNewTrigger)
		}
		return false, cmm.NewEmptyErrorHandler()
	}
	log.Printf("[AGENTS] Juez: trigger %s -> %s", item.Trigger.Tag, request.Decision)
	return created, cmm.NewEmptyErrorHandler()
}

// runFinancialJudge llama al juez hasta tener una salida valida. ok es false si no la dio en r.maxAttempts() intentos
func (r *Runner) runFinancialJudge(ctx context.Context, input JudgeInput, attempts map[string]int) (FinancialJudgeOutput, []RunStep, bool, *cmm.ErrorHandler) {
	var out FinancialJudgeOutput
	steps := []RunStep{}

	for attempt := 1; attempt <= r.maxAttempts(); attempt++ {
		decoded, raw, problems, fatal := callAgent[FinancialJudgeOutput](ctx, r, PromptFinancialJudge, input)
		if !fatal.IsEmtpy() {
			return out, steps, false, fatal
		}
		out = decoded
		if len(problems) == 0 {
			problems = ValidateJudgeOutput(out)
		}

		attempts[AgentFinancialJudge]++
		limited := make([]string, 0, len(problems))
		for _, problem := range problems {
			limited = append(limited, truncate(problem, 4000))
		}
		steps = append(steps, RunStep{Agent: AgentFinancialJudge, Attempt: attempts[AgentFinancialJudge], Output: raw, Problems: limited})
		if len(problems) == 0 {
			return out, steps, true, cmm.NewEmptyErrorHandler()
		}
		input.PreviousAttempt = &previousAttempt{Output: raw, Problems: problems}
	}
	return out, steps, false, cmm.NewEmptyErrorHandler()
}

// reworkTrigger corrige el trigger con los cambios del juez: el Condition Designer solo si se le pidieron cambios, y
// despues el Trigger Composer y el Pine Author, que crean el trigger nuevo. Retorna su id ("" si no se logro, con el
// problema), las condiciones creadas y los pasos de los agentes
func (r *Runner) reworkTrigger(ctx context.Context, run models.AgentRunsModelType, trigger models.TriggersModelType, verdict FinancialJudgeOutput, data *agentContext, attempts map[string]int) (string, []string, []RunStep, string, *cmm.ErrorHandler) {
	pineCode := ""
	if trigger.PineCode != nil {
		pineCode = *trigger.PineCode
	}
	thesis := thesisInputFromRun(run)
	rework := &thesisRun{
		start: RunStart{IDRun: run.ID.Hex()}, steps: []RunStep{}, attempts: attempts, idConditions: []string{},
		feedback: &judgeFeedback{PreviousTrigger: trigger.Tag, PreviousPineCode: pineCode, Summary: verdict.Summary, RequiredChanges: verdict.RequiredChanges},
	}

	designer := lastDesignerOutput(run.Steps)
	if changesFor(verdict, AgentConditionDesigner) {
		out, finish, done, fatal := r.runConditionDesigner(ctx, rework, thesis, *data)
		if !fatal.IsEmtpy() {
			return "", rework.idConditions, rework.steps, "", fatal
		}
		if done {
			return "", rework.idConditions, rework.steps, finish.Error, cmm.NewEmptyErrorHandler()
		}
		designer = out

		conditions, err := r.Client.ListConditions(ctx)
		if !err.IsEmtpy() {
			return "", rework.idConditions, rework.steps, "", err
		}
		data.Conditions = conditions
	}

	finish, fatal := r.runTrigger(ctx, rework, thesis, *data, designer)
	if !fatal.IsEmtpy() {
		return "", rework.idConditions, rework.steps, "", fatal
	}
	if finish.TagStatus != cmm.AgentRunStatusSuccess.Tag {
		return "", rework.idConditions, rework.steps, finish.Error, cmm.NewEmptyErrorHandler()
	}
	return finish.IdTrigger, rework.idConditions, rework.steps, "", cmm.NewEmptyErrorHandler()
}

// judgeInputFor arma la entrada del juez con los datos de la corrida, el trigger y el backtest
func judgeInputFor(run models.AgentRunsModelType, trigger models.TriggersModelType, backtest models.BacktestRunsModelType, data agentContext, reworks int) JudgeInput {
	pineCode := ""
	if trigger.PineCode != nil {
		pineCode = *trigger.PineCode
	}

	chosen := []models.ConditionsModelType{}
	for _, triggerCondition := range trigger.Conditions {
		for _, condition := range data.Conditions {
			if condition.ID == triggerCondition.IDCondition {
				chosen = append(chosen, condition)
			}
		}
	}

	results := models.BacktestResults{}
	if backtest.Results != nil {
		results = *backtest.Results
	}
	metrics := ComputeJudgeMetrics(results.TriggerOnly, backtest.Trades)
	thresholds := DefaultJudgeThresholds()

	riskLogic := map[string]any{}
	if pine := lastAcceptedOutput(run.Steps, AgentPineAuthor, "riskLogic"); pine != nil {
		if value, ok := pine["riskLogic"].(map[string]any); ok {
			riskLogic = value
		}
	}
	composer := lastAcceptedOutput(run.Steps, AgentTriggerComposer, "trigger")
	if composer == nil {
		composer = map[string]any{}
	}

	return JudgeInput{
		Thesis: thesisInputFromRun(run),
		Trigger: judgeTrigger{
			Tag: trigger.Tag, Name: trigger.Name, Description: trigger.Description, Action: trigger.TagAction,
			CandlestickTimeframe: trigger.TagCandlestickTimeframe, MaxCandlestickQty: trigger.MaxCandlestickQty, PineCode: pineCode,
		},
		Composer:   composer,
		RiskLogic:  riskLogic,
		Conditions: summarizeConditions(chosen),
		Backtest: judgeBacktest{
			IdBacktestRun: backtest.ID.Hex(), DatasetFirstBarAt: backtest.DatasetFirstBarAt, DatasetLastBarAt: backtest.DatasetLastBarAt,
			Settings: backtest.Settings, TriggerOnly: results.TriggerOnly, WithConditions: results.WithConditions, Conditions: backtest.Conditions,
		},
		Metrics:    metrics,
		Gates:      EvaluateGates(metrics, thresholds),
		Thresholds: thresholds,
		Reworks:    judgeReworks{Done: reworks, Max: MaxJudgeReworks},
	}
}

// failedBacktestVerdict veredicto de un backtest que fallo: el Pine Author debe corregir el codigo
func failedBacktestVerdict(backtest models.BacktestRunsModelType) FinancialJudgeOutput {
	reason := "sin detalle"
	if backtest.Error != nil {
		reason = *backtest.Error
	}
	if backtest.ErrorTrackingCode != nil {
		reason = fmt.Sprintf("%s (%s)", reason, *backtest.ErrorTrackingCode)
	}
	return FinancialJudgeOutput{
		Decision: cmm.AgentJudgeDecisionChangesRequested,
		Score:    0,
		Summary:  "El backtest del trigger fallo: " + reason,
		Reasons:  []JudgeReason{{Metric: "backtest", Value: backtest.TagStatus, Impact: "NEGATIVE", Comment: reason}},
		RequiredChanges: []RequiredChange{{
			TargetAgent: AgentPineAuthor,
			Change:      "El backtester no pudo simular el pine_code (" + reason + "). Corrige el codigo para que corra y sus alert() de entrada envien stopLoss y takeProfit validos.",
		}},
	}
}

// judgeStepOutput salida que se guarda en el paso del juez: el veredicto final y con que numeros se decidio
func judgeStepOutput(verdict FinancialJudgeOutput, backtest models.BacktestRunsModelType, metrics *JudgeMetrics, gates []GateResult) map[string]any {
	output := toMap(verdict)
	output["idBacktestRun"] = backtest.ID.Hex()
	output["backtestStatus"] = backtest.TagStatus
	if metrics != nil {
		output["metrics"] = toMap(*metrics)
		output["gates"] = gates
	}
	return output
}

// countJudgeReworks veredictos aceptados del juez que pidieron cambios en la corrida
func countJudgeReworks(steps []models.AgentRunStep) int {
	count := 0
	for _, step := range steps {
		if step.Agent == AgentFinancialJudge && len(step.Problems) == 0 && step.Output["decision"] == cmm.AgentJudgeDecisionChangesRequested {
			count++
		}
	}
	return count
}

// stepAttempts ultimo intento de cada agente en la corrida, para seguir la numeracion
func stepAttempts(steps []models.AgentRunStep) map[string]int {
	attempts := map[string]int{}
	for _, step := range steps {
		attempts[step.Agent] = max(attempts[step.Agent], step.Attempt)
	}
	return attempts
}

// lastAcceptedOutput salida del ultimo paso aceptado del agente que tiene el campo key (el Pine Author tambien escribe
// el codigo de las condiciones, sin riskLogic)
func lastAcceptedOutput(steps []models.AgentRunStep, agent string, key string) map[string]any {
	for i := len(steps) - 1; i >= 0; i-- {
		step := steps[i]
		if step.Agent != agent || len(step.Problems) > 0 {
			continue
		}
		if _, has := step.Output[key]; has {
			return step.Output
		}
	}
	return nil
}

// lastDesignerOutput ultima salida aceptada del Condition Designer, vacia si no hay
func lastDesignerOutput(steps []models.AgentRunStep) ConditionDesignerOutput {
	out := ConditionDesignerOutput{ReusedConditions: []ReusedCondition{}, Conditions: []DesignedCondition{}, TechnicalHints: []string{}}
	raw := lastAcceptedOutput(steps, AgentConditionDesigner, "status")
	if raw == nil {
		return out
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return out
	}
	var decoded ConditionDesignerOutput
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return out
	}
	return decoded
}

// changesFor indica si el juez pidio cambios al agente
func changesFor(verdict FinancialJudgeOutput, agent string) bool {
	for _, change := range verdict.RequiredChanges {
		if change.TargetAgent == agent {
			return true
		}
	}
	return false
}

func thesisInputFromRun(run models.AgentRunsModelType) thesisInput {
	return thesisInput{
		IdAsset: run.IDAsset.Hex(), TagAsset: run.TagAsset, Asset: run.Asset,
		IdAction: run.IDAction.Hex(), TagAction: run.TagAction, Thesis: run.Thesis,
	}
}

// toMap value como objeto JSON (los pasos de la corrida guardan objetos)
func toMap(value any) map[string]any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	if err := json.Unmarshal(encoded, &out); err != nil {
		return map[string]any{}
	}
	return out
}
