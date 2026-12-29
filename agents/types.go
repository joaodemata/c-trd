package agents

// Tipos de entrada y salida de los agentes. Deben coincidir 1:1 con schemas/*.schema.json.
// Todo en camelCase: las salidas de los agentes 1 y 2 se envian tal cual a las rutas de creacion de c-trd
//
// Flujo:
//  1. Condition Designer: crea las condiciones que faltan (POST /operation/create/condition). Las de webhook llevan
//     el Pine que escribe el Pine Author en modo condicion (03b_pine_condition_author)
//  2. Trigger Composer: arma el trigger con TODAS las condiciones existentes (POST /operation/create/trigger)
//  3. Pine Author: escribe el pine del trigger (el backtester ejecuta sus alert())
//  4. Financial Judge: despues de las tesis, juzga el backtest de cada trigger que espera al agente financiero:
//     aprueba, rechaza o pide cambios (los agentes 1-3 corrigen el trigger) con las metricas calculadas en Go

// Agentes a los que el juez puede pedir cambios
const (
	AgentConditionDesigner = "CONDITION_DESIGNER"
	AgentTriggerComposer   = "TRIGGER_COMPOSER"
	AgentPineAuthor        = "PINE_AUTHOR"
	// El juez: sus pasos quedan en la corrida que creo el trigger
	AgentFinancialJudge = "FINANCIAL_JUDGE"
)

// Rol de una condicion respecto a la accion del trigger
const (
	DirectionSupportsAction = "SUPPORTS_ACTION"
	DirectionRiskFilter     = "RISK_FILTER"
)

// Limites de diseño (mas estrictos que los del backend)
const (
	// El backend acepta 60s; los agentes no consultan una fuente externa mas de una vez cada 15 minutos
	AgentMinIntervalSeconds = 900
	MaxConditionsPerDesign  = 4
	MaxConditionsPerTrigger = 5
	MaxCandlestickQty       = 500
)

// ---------- Agente 1: Condition Designer ----------

type ConditionDesignerOutput struct {
	Status string `json:"status"` // OK | NEEDS_INPUT
	// Condiciones existentes que ya cubren la tesis, se le pasan al Trigger Composer como sugerencia
	ReusedConditions []ReusedCondition   `json:"reusedConditions"`
	Conditions       []DesignedCondition `json:"conditions"`
	TechnicalHints   []string            `json:"technicalHints"`
	MissingCallbacks []MissingCallback   `json:"missingCallbacks"`
	Questions        []string            `json:"questions"`
}

type ReusedCondition struct {
	IdCondition string `json:"idCondition"`
	Rationale   string `json:"rationale"`
}

// DesignedCondition body de POST /operation/create/condition (CreateConditionFormat + VisibilityFormat)
// mas los campos de razonamiento (rationale, directionCheck) y la especificacion del Pine (webhook) que no se envian.
// Con isWebhookOnly true idApi, parameters, callbackFunction y parametersCallback van vacios
type DesignedCondition struct {
	Tag                string            `json:"tag"`
	Name               string            `json:"name"`
	Description        string            `json:"description"`
	IdTypeCondition    string            `json:"idTypeCondition"`
	IsWebhookOnly      bool              `json:"isWebhookOnly"`
	IdApi              string            `json:"idApi"`
	Parameters         map[string]string `json:"parameters"`
	CallbackFunction   string            `json:"callbackFunction"`
	ParametersCallback map[string]string `json:"parametersCallback"`
	IntervalSeconds    int               `json:"intervalSeconds"`
	IdTypeVisibility   string            `json:"idTypeVisibility"`
	AllowedUsers       []string          `json:"allowedUsers"`
	Rationale          string            `json:"rationale"`
	DirectionCheck     string            `json:"directionCheck"` // SUPPORTS_ACTION | RISK_FILTER
	// Solo condiciones de webhook: lo que debe implementar el Pine; campos vacios en las de cronjob
	Webhook WebhookConditionSpec `json:"webhook"`
}

// WebhookConditionSpec lo que el Pine de una condicion de webhook evalua y en que grafico corre la alerta
type WebhookConditionSpec struct {
	ChartSymbol            string `json:"chartSymbol"`            // simbolo de TradingView (ej: TVC:DXY)
	IdCandlestickTimeframe string `json:"idCandlestickTimeframe"` // catalogo TYPE_CANDLE_STICK
	Brief                  string `json:"brief"`                  // regla que hace la condicion verdadera
}

type MissingCallback struct {
	ProposedID     string   `json:"proposedId"`
	Provider       string   `json:"provider"`
	DataNeeded     string   `json:"dataNeeded"`
	EvaluationRule string   `json:"evaluationRule"`
	Parameters     []string `json:"parameters"`
}

// ---------- Agente 2: Trigger Composer ----------

type TriggerComposerOutput struct {
	Status  string          `json:"status"` // OK | NEEDS_INPUT
	Trigger ComposedTrigger `json:"trigger"`
	// Una entrada por cada id de trigger.conditions, explica por que se eligio
	ConditionChoices []ConditionChoice `json:"conditionChoices"`
	// Condiciones existentes descartadas que parecian relevantes y por que
	DiscardedConditions []DiscardedCondition `json:"discardedConditions"`
	// Condiciones que faltan y que el Condition Designer deberia crear antes de repetir este paso
	RequestedConditions []string `json:"requestedConditions"`
	// Idea tecnica de entrada para el Pine Author (setup, temporalidad, invalidacion)
	TechnicalBrief string   `json:"technicalBrief"`
	Questions      []string `json:"questions"`
}

// ComposedTrigger body de POST /operation/create/trigger (CreateTriggerFormat + VisibilityFormat)
type ComposedTrigger struct {
	Tag                    string   `json:"tag"`
	Name                   string   `json:"name"`
	Description            string   `json:"description"`
	IdAsset                string   `json:"idAsset"`
	IdAction               string   `json:"idAction"`
	Conditions             []string `json:"conditions"`
	IdCandlestickTimeframe string   `json:"idCandlestickTimeframe"`
	MaxCandlestickQty      int      `json:"maxCandlestickQty"`
	IdTypeVisibility       string   `json:"idTypeVisibility"`
	AllowedUsers           []string `json:"allowedUsers"`
}

type ConditionChoice struct {
	IdCondition    string `json:"idCondition"`
	DirectionCheck string `json:"directionCheck"` // SUPPORTS_ACTION | RISK_FILTER
	Rationale      string `json:"rationale"`
}

type DiscardedCondition struct {
	IdCondition string `json:"idCondition"`
	Reason      string `json:"reason"`
}

// ---------- Agente 3: Pine Author ----------

// PineAuthorOutput el tag, accion, temporalidad y velas los decide el Trigger Composer; el pine debe respetarlos
type PineAuthorOutput struct {
	PineIndicator string    `json:"pineIndicator"` // se envia como "code" al crear el trigger (triggers.pine_code)
	PineStrategy  string    `json:"pineStrategy"`  // solo backtest, se guarda en la corrida
	RiskLogic     RiskLogic `json:"riskLogic"`
	AlertSetup    string    `json:"alertSetup"`
	Changes       []string  `json:"changes"`
}

// PineConditionOutput salida del Pine Author en modo condicion: el indicador se envia como "code" al crear la
// condicion de webhook (conditions.pine_code)
type PineConditionOutput struct {
	PineIndicator string   `json:"pineIndicator"`
	AlertSetup    string   `json:"alertSetup"`
	Changes       []string `json:"changes"`
}

type RiskLogic struct {
	StopLossMethod   string  `json:"stopLossMethod"`
	TakeProfitMethod string  `json:"takeProfitMethod"`
	PlannedRR        float64 `json:"plannedRR"`
}

// ---------- Agente 4: Financial Judge ----------

type FinancialJudgeOutput struct {
	Decision        string           `json:"decision"` // APPROVED | REJECTED | CHANGES_REQUESTED
	Score           int              `json:"score"`
	Summary         string           `json:"summary"`
	Reasons         []JudgeReason    `json:"reasons"`
	RequiredChanges []RequiredChange `json:"requiredChanges"`
}

type JudgeReason struct {
	Metric  string `json:"metric"`
	Value   string `json:"value"`
	Impact  string `json:"impact"` // POSITIVE | NEGATIVE | NEUTRAL
	Comment string `json:"comment"`
}

type RequiredChange struct {
	TargetAgent string `json:"targetAgent"` // CONDITION_DESIGNER | TRIGGER_COMPOSER | PINE_AUTHOR
	Change      string `json:"change"`
}
