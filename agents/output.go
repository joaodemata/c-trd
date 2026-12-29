package agents

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"strings"

	cmm "c_trd/common"
)

// Los prompts y schemas van dentro del binario del runner, no hay que copiarlos al servidor
//
//go:embed prompts/*.md schemas/*.json
var promptFiles embed.FS

const (
	PromptConditionDesigner = "01_condition_designer"
	PromptTriggerComposer   = "02_trigger_composer"
	PromptPineAuthor        = "03_pine_author"
	// Pine Author en modo condicion: escribe el Pine de una condicion de webhook
	PromptPineConditionAuthor = "03b_pine_condition_author"
	// Juez del backtest de los triggers que esperan al agente financiero
	PromptFinancialJudge = "04_financial_judge"

	// Empresa de agentes (fase 0): los tres analistas comparten el schema 05_analyst
	PromptMacroeconomist   = "05_macroeconomist"
	PromptTrendAnalyst     = "06_trend_analyst"
	PromptFinancialAnalyst = "07_financial_analyst"
	PromptCeo              = "08_ceo"
	// Guia del snapshot y reglas comunes que va antes de cada prompt de la empresa
	promptCompanyContext = "00_company_context"
	schemaAnalyst        = "05_analyst"
)

// promptSchemas schema de los prompts que no usan uno con su mismo nombre
var promptSchemas = map[string]string{
	PromptMacroeconomist:   schemaAnalyst,
	PromptTrendAnalyst:     schemaAnalyst,
	PromptFinancialAnalyst: schemaAnalyst,
}

// LoadPrompt retorna el system prompt de un agente con su JSON schema al final, para que sepa el formato exacto
func LoadPrompt(name string) (string, *cmm.ErrorHandler) {
	prompt, err := promptFiles.ReadFile("prompts/" + name + ".md")
	if err != nil {
		return "", cmm.NewErrorHandler(err, fmt.Sprintf("No existe el prompt %s", name), cmm.LevelFatal, "AGOUTE001")
	}
	schemaName := name
	if shared, ok := promptSchemas[name]; ok {
		schemaName = shared
	}
	schema, err := promptFiles.ReadFile("schemas/" + schemaName + ".schema.json")
	if err != nil {
		return "", cmm.NewErrorHandler(err, fmt.Sprintf("No existe el schema %s", schemaName), cmm.LevelFatal, "AGOUTE006")
	}
	return fmt.Sprintf("%s\n\n## JSON schema of your answer (schemas/%s.schema.json)\n\n```json\n%s\n```\n", prompt, schemaName, schema), cmm.NewEmptyErrorHandler()
}

// LoadCompanyPrompt system prompt de un agente de la empresa: la guia comun (snapshot, acciones, evidencia y
// seguridad) seguida del prompt del rol y su schema
func LoadCompanyPrompt(name string) (string, *cmm.ErrorHandler) {
	context, err := promptFiles.ReadFile("prompts/" + promptCompanyContext + ".md")
	if err != nil {
		return "", cmm.NewErrorHandler(err, "No existe la guia comun de la empresa de agentes", cmm.LevelFatal, "AGOUTE007")
	}
	prompt, errPrompt := LoadPrompt(name)
	if !errPrompt.IsEmtpy() {
		return "", errPrompt
	}
	return string(context) + "\n\n" + prompt, cmm.NewEmptyErrorHandler()
}

// ExtractJSONObject toma el objeto JSON de la respuesta del agente aunque venga dentro de ``` o con texto alrededor
func ExtractJSONObject(text string) (string, *cmm.ErrorHandler) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return "", cmm.NewErrorHandler(fmt.Errorf("no json object"), "La respuesta no contiene un objeto JSON", cmm.LevelError, "AGOUTE002")
	}

	candidate := text[start : end+1]
	if !json.Valid([]byte(candidate)) {
		return "", cmm.NewErrorHandler(fmt.Errorf("invalid json"), "La respuesta no es un JSON valido", cmm.LevelError, "AGOUTE003")
	}
	return candidate, cmm.NewEmptyErrorHandler()
}

// DecodeAgentOutput decodifica la salida de un agente al tipo de su schema (sin campos desconocidos) y retorna tambien
// el objeto crudo que se guarda en los pasos de la corrida
func DecodeAgentOutput[T any](text string) (T, map[string]any, *cmm.ErrorHandler) {
	var out T
	raw := map[string]any{}

	object, err := ExtractJSONObject(text)
	if !err.IsEmtpy() {
		return out, raw, err
	}

	if errRaw := json.Unmarshal([]byte(object), &raw); errRaw != nil {
		return out, map[string]any{}, cmm.NewErrorHandler(errRaw, "La respuesta no es un objeto JSON", cmm.LevelError, "AGOUTE004")
	}

	decoder := json.NewDecoder(bytes.NewReader([]byte(object)))
	decoder.DisallowUnknownFields()
	if errDecode := decoder.Decode(&out); errDecode != nil {
		return out, raw, cmm.NewErrorHandler(errDecode, fmt.Sprintf("La respuesta no cumple el schema: %v", errDecode), cmm.LevelError, "AGOUTE005")
	}
	return out, raw, cmm.NewEmptyErrorHandler()
}

// ValidatePineOutput revisa lo minimo del contrato del Pine Author antes de guardar el codigo en el trigger. El
// backtest ejecuta el indicator y lee los mensajes de sus alert(): las entradas deben llevar stopLoss y takeProfit
func ValidatePineOutput(out PineAuthorOutput) []string {
	problems := []string{}
	checks := []struct {
		ok      bool
		problem string
	}{
		{strings.Contains(out.PineIndicator, "//@version=6"), "pineIndicator: falta //@version=6"},
		{strings.Contains(out.PineIndicator, "indicator("), "pineIndicator: falta indicator(...)"},
		{strings.Contains(out.PineIndicator, "alert("), "pineIndicator: falta alert(...)"},
		{strings.Contains(out.PineIndicator, cmm.CodeWebhookPlaceholder), "pineIndicator: falta el placeholder " + cmm.CodeWebhookPlaceholder},
		{!strings.Contains(out.PineIndicator, "{{ID_CANCEL}}"), "pineIndicator: {{ID_CANCEL}} debe reemplazarse por un id de cancelReasons"},
		{strings.Contains(out.PineIndicator, `stopLoss`), "pineIndicator: el mensaje de entrada debe llevar stopLoss (el backtest lo necesita)"},
		{strings.Contains(out.PineIndicator, `takeProfit`), "pineIndicator: el mensaje de entrada debe llevar takeProfit (el backtest lo necesita)"},
		{strings.Contains(out.PineStrategy, "//@version=6"), "pineStrategy: falta //@version=6"},
		{strings.Contains(out.PineStrategy, "strategy("), "pineStrategy: falta strategy(...)"},
		{len(out.PineIndicator) <= 65536, "pineIndicator: supera 64 KB"},
		{out.RiskLogic.PlannedRR >= 2, fmt.Sprintf("riskLogic.plannedRR=%v menor que 2", out.RiskLogic.PlannedRR)},
	}
	for _, check := range checks {
		if !check.ok {
			problems = append(problems, check.problem)
		}
	}
	return problems
}

// ValidatePineConditionOutput revisa lo minimo del contrato del Pine de una condicion de webhook: un indicator() que
// llama al hook de condiciones con el placeholder del id_webhook y envia el status activo y el inactivo
func ValidatePineConditionOutput(out PineConditionOutput) []string {
	problems := []string{}
	checks := []struct {
		ok      bool
		problem string
	}{
		{strings.Contains(out.PineIndicator, "//@version=6"), "pineIndicator: falta //@version=6"},
		{strings.Contains(out.PineIndicator, "indicator("), "pineIndicator: falta indicator(...)"},
		{!strings.Contains(out.PineIndicator, "strategy("), "pineIndicator: una condicion no lleva strategy(...)"},
		{strings.Contains(out.PineIndicator, "alert("), "pineIndicator: falta alert(...)"},
		{strings.Contains(out.PineIndicator, cmm.CodeWebhookPlaceholder), "pineIndicator: falta el placeholder " + cmm.CodeWebhookPlaceholder},
		{strings.Contains(out.PineIndicator, "tagStatus"), "pineIndicator: el mensaje debe llevar tagStatus"},
		{strings.Contains(out.PineIndicator, cmm.GenericStatusActive.Tag), "pineIndicator: falta el envio de " + cmm.GenericStatusActive.Tag},
		{strings.Contains(out.PineIndicator, cmm.GenericStatusInactive.Tag), "pineIndicator: falta el envio de " + cmm.GenericStatusInactive.Tag},
		{len(out.PineIndicator) <= 65536, "pineIndicator: supera 64 KB"},
	}
	for _, check := range checks {
		if !check.ok {
			problems = append(problems, check.problem)
		}
	}
	return problems
}

// ValidateJudgeOutput revisa el contrato del Financial Judge: decision y score validos, al menos una razon y, al pedir
// cambios, al menos un cambio dirigido a un agente que lo pueda hacer
func ValidateJudgeOutput(out FinancialJudgeOutput) []string {
	problems := []string{}
	decisions := map[string]bool{cmm.AgentJudgeDecisionApproved: true, cmm.AgentJudgeDecisionRejected: true, cmm.AgentJudgeDecisionChangesRequested: true}
	if !decisions[out.Decision] {
		problems = append(problems, fmt.Sprintf("decision=%q debe ser APPROVED, REJECTED o CHANGES_REQUESTED", out.Decision))
	}
	if out.Score < 0 || out.Score > 100 {
		problems = append(problems, fmt.Sprintf("score=%d debe estar entre 0 y 100", out.Score))
	}
	if strings.TrimSpace(out.Summary) == "" {
		problems = append(problems, "summary vacio")
	}
	if len(out.Reasons) == 0 {
		problems = append(problems, "reasons debe tener al menos una razon")
	}
	impacts := map[string]bool{"POSITIVE": true, "NEGATIVE": true, "NEUTRAL": true}
	for i, reason := range out.Reasons {
		if !impacts[reason.Impact] {
			problems = append(problems, fmt.Sprintf("reasons[%d].impact=%q debe ser POSITIVE, NEGATIVE o NEUTRAL", i, reason.Impact))
		}
	}

	targets := map[string]bool{AgentConditionDesigner: true, AgentTriggerComposer: true, AgentPineAuthor: true}
	if out.Decision == cmm.AgentJudgeDecisionChangesRequested && len(out.RequiredChanges) == 0 {
		problems = append(problems, "CHANGES_REQUESTED necesita al menos un requiredChanges")
	}
	for i, change := range out.RequiredChanges {
		if !targets[change.TargetAgent] {
			problems = append(problems, fmt.Sprintf("requiredChanges[%d].targetAgent=%q debe ser CONDITION_DESIGNER, TRIGGER_COMPOSER o PINE_AUTHOR", i, change.TargetAgent))
		}
		if strings.TrimSpace(change.Change) == "" {
			problems = append(problems, fmt.Sprintf("requiredChanges[%d].change vacio", i))
		}
	}
	return problems
}

// RequestBody body de POST /operation/create/condition: la condicion sin los campos de razonamiento ni la
// especificacion del Pine. code (Pine del modo condicion) solo se envia en las condiciones de webhook
func (c DesignedCondition) RequestBody(code string) map[string]any {
	body := map[string]any{
		"tag":                c.Tag,
		"name":               c.Name,
		"description":        c.Description,
		"idTypeCondition":    c.IdTypeCondition,
		"isWebhookOnly":      c.IsWebhookOnly,
		"idApi":              c.IdApi,
		"parameters":         emptyIfNil(c.Parameters),
		"callbackFunction":   c.CallbackFunction,
		"parametersCallback": emptyIfNil(c.ParametersCallback),
		"intervalSeconds":    c.IntervalSeconds,
		"idTypeVisibility":   c.IdTypeVisibility,
		"allowedUsers":       nonNilStrings(c.AllowedUsers),
	}
	if c.IsWebhookOnly && code != "" {
		body["code"] = code
	}
	return body
}

// RequestBody body de POST /operation/create/trigger con el codigo del Pine Author
func (t ComposedTrigger) RequestBody(code string) map[string]any {
	return map[string]any{
		"tag":                    t.Tag,
		"name":                   t.Name,
		"description":            t.Description,
		"idAsset":                t.IdAsset,
		"idAction":               t.IdAction,
		"conditions":             nonNilStrings(t.Conditions),
		"idCandlestickTimeframe": t.IdCandlestickTimeframe,
		"maxCandlestickQty":      t.MaxCandlestickQty,
		"idTypeVisibility":       t.IdTypeVisibility,
		"allowedUsers":           nonNilStrings(t.AllowedUsers),
		"code":                   code,
	}
}

func emptyIfNil(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	return values
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
