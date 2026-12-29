package format_validates

import (
	"c_trd/common"
	"time"
)

// Definimos los format validates co la estructura

// GoogleTrendsUploadFormat campos del multipart que acompañan al CSV exportado de Google Trends
type GoogleTrendsUploadFormat struct {
	IdAsset string `form:"idAsset" validate:"required,mongodb"`
}

// GoogleTrendsSeriesFormat asset del que se quiere leer la serie del CSV
type GoogleTrendsSeriesFormat struct {
	IdAsset string `json:"idAsset" validate:"required,mongodb"`
}

// CreateTriggerFormat datos para registrar un trigger. Conditions es opcional y no puede repetir ids. Code es opcional.
// La visibilidad se valida aparte con VisibilityFormatValidate
type CreateTriggerFormat struct {
	Tag                    string   `json:"tag" validate:"required"`
	Name                   string   `json:"name" validate:"required"`
	Description            string   `json:"description" validate:"required"`
	IdAsset                string   `json:"idAsset" validate:"required,mongodb"`
	IdAction               string   `json:"idAction" validate:"required,mongodb"`
	Conditions             []string `json:"conditions" validate:"omitempty,unique,dive,mongodb"`
	IdCandlestickTimeframe string   `json:"idCandlestickTimeframe" validate:"required,mongodb"`
	MaxCandlestickQty      int      `json:"maxCandlestickQty" validate:"required,gt=0"`
	// Codigo que dispara el trigger en el sistema externo (ej: Pine de TradingView). Opcional, maximo 64 KB
	Code *string `json:"code" validate:"omitempty,max=65536"`
}

var CreateTriggerFormatValidate = common.FormatValidateMiddleware[CreateTriggerFormat]

// UpdateTriggerFormat trigger a reemplazar y todos los datos del trigger nuevo (mismas reglas que CreateTriggerFormat).
// Si code no se envia se conserva el del trigger anterior.
// Los campos no se embeben porque el validador reportaria los errores como CreateTriggerFormat.<campo>
type UpdateTriggerFormat struct {
	IdTrigger              string   `json:"idTrigger" validate:"required,mongodb"`
	Tag                    string   `json:"tag" validate:"required"`
	Name                   string   `json:"name" validate:"required"`
	Description            string   `json:"description" validate:"required"`
	IdAsset                string   `json:"idAsset" validate:"required,mongodb"`
	IdAction               string   `json:"idAction" validate:"required,mongodb"`
	Conditions             []string `json:"conditions" validate:"omitempty,unique,dive,mongodb"`
	IdCandlestickTimeframe string   `json:"idCandlestickTimeframe" validate:"required,mongodb"`
	MaxCandlestickQty      int      `json:"maxCandlestickQty" validate:"required,gt=0"`
	// Codigo que dispara el trigger en el sistema externo (ej: Pine de TradingView). Opcional, maximo 64 KB
	Code *string `json:"code" validate:"omitempty,max=65536"`
}

var UpdateTriggerFormatValidate = common.FormatValidateMiddleware[UpdateTriggerFormat]

// CreateConditionFormat datos para registrar una condicion. Con isWebhookOnly false (por defecto) la evalua el cronjob
// sobre una API: los valores de los parametros se envian como texto y se validan contra el tipo de dato de la API en el
// data validate, y parametersCallback sigue las mismas reglas contra los parametros del callback. Con isWebhookOnly true
// el status solo cambia por POST /hook/condition: solo se usan tag, name, description, idTypeCondition e intervalSeconds
// (vencimiento del status activo sin heartbeat) y code (Pine que llama al hook, opcional); idApi, parameters,
// callbackFunction y parametersCallback se ignoran. Con isWebhookOnly false code se ignora. El intervalo minimo es el del ticker (60s). La visibilidad se valida aparte con VisibilityFormatValidate
type CreateConditionFormat struct {
	Tag                string            `json:"tag" validate:"required"`
	Name               string            `json:"name" validate:"required"`
	Description        string            `json:"description" validate:"required"`
	IdTypeCondition    string            `json:"idTypeCondition" validate:"required,mongodb"`
	IdApi              string            `json:"idApi" validate:"required_if=IsWebhookOnly false,omitempty,mongodb"`
	IsWebhookOnly      bool              `json:"isWebhookOnly"`
	Parameters         map[string]string `json:"parameters"`
	CallbackFunction   string            `json:"callbackFunction" validate:"required_if=IsWebhookOnly false"`
	ParametersCallback map[string]string `json:"parametersCallback"`
	IntervalSeconds    int               `json:"intervalSeconds" validate:"required,min=60"`
	// Codigo de Pine (TradingView) que llama al hook de condiciones. Opcional, maximo 64 KB
	Code *string `json:"code" validate:"omitempty,max=65536"`
}

var CreateConditionFormatValidate = common.FormatValidateMiddleware[CreateConditionFormat]

// VisibilityFormat visibilidad (catalogo TYPE_VISIBILITY) de un trigger o condicion, viene en el mismo body.
// allowedUsers solo se envia si la visibilidad es lista blanca
type VisibilityFormat struct {
	IdTypeVisibility string   `json:"idTypeVisibility" validate:"required,mongodb"`
	AllowedUsers     []string `json:"allowedUsers" validate:"omitempty,unique,dive,mongodb"`
}

// Se inyecta en "visibilityPayload" porque "payload" lo ocupa el format validate de la ruta
var VisibilityFormatValidate = common.FormatValidateMiddlewareWithKey[VisibilityFormat]("visibilityPayload")

// El CSV llega en el campo "file" (maximo 1 MB)
var GoogleTrendsUploadFormatValidate = common.FileFormatValidateMiddleware[GoogleTrendsUploadFormat](common.FileUploadConfig{
	Field:      "file",
	MaxBytes:   1 << 20,
	Extensions: []string{".csv"},
})

var GoogleTrendsSeriesFormatValidate = common.FormatValidateMiddleware[GoogleTrendsSeriesFormat]

// ---------- Agentes ----------

// CreateAgentThesisFormat tesis que el super usuario o la empresa de agentes deja en la cola (asset, accion e idea).
// rationale y proposedBy solo los envia el usuario agente, el data validate los exige segun el privilegio
type CreateAgentThesisFormat struct {
	IdAsset    string `json:"idAsset" validate:"required,mongodb"`
	IdAction   string `json:"idAction" validate:"required,mongodb"`
	Thesis     string `json:"thesis" validate:"required,min=20,max=2000"`
	Rationale  string `json:"rationale" validate:"omitempty,min=20,max=4000"`
	ProposedBy string `json:"proposedBy" validate:"omitempty,oneof=MACROECONOMIST TREND_ANALYST FINANCIAL_ANALYST CEO"`
}

var CreateAgentThesisFormatValidate = common.FormatValidateMiddleware[CreateAgentThesisFormat]

// DeleteAgentThesisFormat tesis pendiente a sacar de la cola
type DeleteAgentThesisFormat struct {
	IdThesis string `json:"idThesis" validate:"required,mongodb"`
}

var DeleteAgentThesisFormatValidate = common.FormatValidateMiddleware[DeleteAgentThesisFormat]

// AgentRunStepFormat un intento de un agente. output es la salida JSON del agente tal cual
type AgentRunStepFormat struct {
	Agent    string         `json:"agent" validate:"required,oneof=CONDITION_DESIGNER TRIGGER_COMPOSER PINE_AUTHOR FINANCIAL_JUDGE"`
	Attempt  int            `json:"attempt" validate:"required,min=1,max=10"`
	Output   map[string]any `json:"output"`
	Problems []string       `json:"problems" validate:"omitempty,max=100,dive,max=4000"`
}

// FinishAgentRunFormat resultado con el que el runner cierra la corrida de una tesis. requeue devuelve la tesis a la
// cola (ej: se acabo el uso del plan de Claude) en vez de dejarla procesada
type FinishAgentRunFormat struct {
	IdRun      string               `json:"idRun" validate:"required,mongodb"`
	TagStatus  string               `json:"tagStatus" validate:"required,oneof=RUN-SUCCESS RUN-NEEDS-INPUT RUN-FAILED"`
	Steps      []AgentRunStepFormat `json:"steps" validate:"omitempty,max=50,dive"`
	Conditions []string             `json:"conditions" validate:"omitempty,unique,dive,mongodb"`
	IdTrigger  string               `json:"idTrigger" validate:"omitempty,mongodb"`
	Error      string               `json:"error" validate:"omitempty,max=4000"`
	Requeue    bool                 `json:"requeue"`
}

var FinishAgentRunFormatValidate = common.FormatValidateMiddleware[FinishAgentRunFormat]

// JudgeAgentTriggerFormat veredicto del Financial Judge sobre un trigger que espera al agente financiero. comment es el
// resumen del juez (se guarda como revision al rechazar o pedir cambios). Con CHANGES_REQUESTED, idNewTrigger es el
// trigger que ya crearon los agentes con los cambios. conditions son las condiciones que crearon al corregirlo (tambien
// con REJECTED si la correccion fallo); no se envia con APPROVED
type JudgeAgentTriggerFormat struct {
	IdTrigger    string               `json:"idTrigger" validate:"required,mongodb"`
	Decision     string               `json:"decision" validate:"required,oneof=APPROVED REJECTED CHANGES_REQUESTED"`
	Comment      string               `json:"comment" validate:"required,max=4000"`
	Steps        []AgentRunStepFormat `json:"steps" validate:"required,min=1,max=50,dive"`
	IdNewTrigger string               `json:"idNewTrigger" validate:"omitempty,mongodb"`
	Conditions   []string             `json:"conditions" validate:"omitempty,unique,dive,mongodb"`
}

var JudgeAgentTriggerFormatValidate = common.FormatValidateMiddleware[JudgeAgentTriggerFormat]

// Decisiones del super usuario sobre lo que queda pendiente de aprobacion
const (
	ReviewDecisionApprove = "APPROVE"
	ReviewDecisionReject  = "REJECT"
)

// ReviewConditionFormat aprobacion o rechazo de una condicion pendiente de aprobacion. comment es obligatorio al
// rechazar: la empresa de agentes lo lee para no volver a proponer lo mismo
type ReviewConditionFormat struct {
	IdCondition string `json:"idCondition" validate:"required,mongodb"`
	Decision    string `json:"decision" validate:"required,oneof=APPROVE REJECT"`
	Comment     string `json:"comment" validate:"required_if=Decision REJECT,max=2000"`
}

var ReviewConditionFormatValidate = common.FormatValidateMiddleware[ReviewConditionFormat]

// ReviewTriggerFormat aprobacion o rechazo de un trigger pendiente de aprobacion. comment es obligatorio al rechazar
type ReviewTriggerFormat struct {
	IdTrigger string `json:"idTrigger" validate:"required,mongodb"`
	Decision  string `json:"decision" validate:"required,oneof=APPROVE REJECT"`
	Comment   string `json:"comment" validate:"required_if=Decision REJECT,max=2000"`
}

var ReviewTriggerFormatValidate = common.FormatValidateMiddleware[ReviewTriggerFormat]

// ---------- Propuestas de la empresa de agentes ----------

// CreateAgentProposalFormat propuesta del usuario agente que no es una tesis. idCondition solo va (y es obligatorio,
// lo exige el data validate) en PROPOSAL-CONDITION-ADJUST y PROPOSAL-CONDITION-RETIRE
type CreateAgentProposalFormat struct {
	TagType     string         `json:"tagType" validate:"required,oneof=PROPOSAL-ASSET PROPOSAL-CONDITION-ADJUST PROPOSAL-CONDITION-RETIRE PROPOSAL-CALLBACK PROPOSAL-FEATURE"`
	ProposedBy  string         `json:"proposedBy" validate:"required,oneof=MACROECONOMIST TREND_ANALYST FINANCIAL_ANALYST CEO CTO"`
	Title       string         `json:"title" validate:"required,min=5,max=200"`
	Rationale   string         `json:"rationale" validate:"required,min=20,max=4000"`
	Payload     map[string]any `json:"payload"`
	Evidence    []string       `json:"evidence" validate:"omitempty,max=20,dive,required,max=1000"`
	IdCondition string         `json:"idCondition" validate:"omitempty,mongodb"`
}

var CreateAgentProposalFormatValidate = common.FormatValidateMiddleware[CreateAgentProposalFormat]

// AgentCompanyStepFormat un intento de un analista o del CEO
type AgentCompanyStepFormat struct {
	Agent    string         `json:"agent" validate:"required,oneof=MACROECONOMIST TREND_ANALYST FINANCIAL_ANALYST CEO"`
	Attempt  int            `json:"attempt" validate:"required,min=1,max=10"`
	Output   map[string]any `json:"output"`
	Problems []string       `json:"problems" validate:"omitempty,max=100,dive,max=4000"`
}

// AgentCompanyIdeaFormat resumen de una idea de un analista
type AgentCompanyIdeaFormat struct {
	IdeaId     string `json:"ideaId" validate:"required,max=50"`
	Role       string `json:"role" validate:"required,oneof=MACROECONOMIST TREND_ANALYST FINANCIAL_ANALYST"`
	Kind       string `json:"kind" validate:"required,max=50"`
	Title      string `json:"title" validate:"required,max=200"`
	Rationale  string `json:"rationale" validate:"required,max=4000"`
	Confidence string `json:"confidence" validate:"required,oneof=LOW MEDIUM HIGH"`
}

// AgentCompanyDiscardFormat idea que descarto el CEO
type AgentCompanyDiscardFormat struct {
	IdeaId string `json:"ideaId" validate:"required,max=50"`
	Reason string `json:"reason" validate:"required,max=500"`
}

// CreateAgentCompanyRunFormat resultado de la corrida semanal de la empresa de agentes. memo es obligatorio si termino
// bien: es lo que se envia al super usuario
type CreateAgentCompanyRunFormat struct {
	TagStatus string                      `json:"tagStatus" validate:"required,oneof=RUN-SUCCESS RUN-FAILED"`
	StartedAt time.Time                   `json:"startedAt" validate:"required"`
	Memo      string                      `json:"memo" validate:"required_if=TagStatus RUN-SUCCESS,max=3500"`
	Ideas     []AgentCompanyIdeaFormat    `json:"ideas" validate:"omitempty,max=50,dive"`
	Discarded []AgentCompanyDiscardFormat `json:"discarded" validate:"omitempty,max=50,dive"`
	Theses    []string                    `json:"theses" validate:"omitempty,max=20,unique,dive,mongodb"`
	Proposals []string                    `json:"proposals" validate:"omitempty,max=20,unique,dive,mongodb"`
	Errors    []string                    `json:"errors" validate:"omitempty,max=50,dive,max=4000"`
	Steps     []AgentCompanyStepFormat    `json:"steps" validate:"omitempty,max=50,dive"`
	// Instrucciones pendientes del super usuario que leyo la corrida: se marcan como leidas si termino bien
	Instructions []string `json:"instructions" validate:"omitempty,max=20,unique,dive,mongodb"`
}

var CreateAgentCompanyRunFormatValidate = common.FormatValidateMiddleware[CreateAgentCompanyRunFormat]

// ReviewAgentProposalFormat aprobacion o rechazo de una propuesta pendiente. comment es obligatorio al rechazar
type ReviewAgentProposalFormat struct {
	IdProposal string `json:"idProposal" validate:"required,mongodb"`
	Decision   string `json:"decision" validate:"required,oneof=APPROVE REJECT"`
	Comment    string `json:"comment" validate:"required_if=Decision REJECT,max=2000"`
}

var ReviewAgentProposalFormatValidate = common.FormatValidateMiddleware[ReviewAgentProposalFormat]

// CreateAgentInstructionFormat instruccion o idea del super usuario para la siguiente corrida de la empresa de agentes
type CreateAgentInstructionFormat struct {
	Instruction string `json:"instruction" validate:"required,min=10,max=1000"`
}

var CreateAgentInstructionFormatValidate = common.FormatValidateMiddleware[CreateAgentInstructionFormat]

// DeleteAgentInstructionFormat instruccion pendiente a borrar
type DeleteAgentInstructionFormat struct {
	IdInstruction string `json:"idInstruction" validate:"required,mongodb"`
}

var DeleteAgentInstructionFormatValidate = common.FormatValidateMiddleware[DeleteAgentInstructionFormat]

// CreateAgentRunRequestFormat corrida a demanda: la empresa de agentes (con una instruccion opcional) o los agentes de
// las tesis. El data validate rechaza la instruccion en el flujo de los agentes
type CreateAgentRunRequestFormat struct {
	TagFlow     string `json:"tagFlow" validate:"required,oneof=REQUEST-FLOW-COMPANY REQUEST-FLOW-AGENTS"`
	Instruction string `json:"instruction" validate:"omitempty,min=10,max=1000"`
}

var CreateAgentRunRequestFormatValidate = common.FormatValidateMiddleware[CreateAgentRunRequestFormat]

// DeleteAgentRunRequestFormat corrida a demanda pendiente a cancelar
type DeleteAgentRunRequestFormat struct {
	IdRequest string `json:"idRequest" validate:"required,mongodb"`
}

var DeleteAgentRunRequestFormatValidate = common.FormatValidateMiddleware[DeleteAgentRunRequestFormat]

// FinishAgentRunRequestFormat cierre de la corrida a demanda que tomo el runner. error es obligatorio si fallo
type FinishAgentRunRequestFormat struct {
	IdRequest string `json:"idRequest" validate:"required,mongodb"`
	TagStatus string `json:"tagStatus" validate:"required,oneof=REQUEST-DONE REQUEST-FAILED"`
	Error     string `json:"error" validate:"required_if=TagStatus REQUEST-FAILED,max=4000"`
}

var FinishAgentRunRequestFormatValidate = common.FormatValidateMiddleware[FinishAgentRunRequestFormat]

// ---------- Eliminar y revivir ----------

// DeleteConditionFormat condicion activa o inactiva a eliminar (STATUS-DEAD)
type DeleteConditionFormat struct {
	IdCondition string `json:"idCondition" validate:"required,mongodb"`
}

var DeleteConditionFormatValidate = common.FormatValidateMiddleware[DeleteConditionFormat]

// ReviveConditionFormat condicion eliminada a revivir
type ReviveConditionFormat struct {
	IdCondition string `json:"idCondition" validate:"required,mongodb"`
}

var ReviveConditionFormatValidate = common.FormatValidateMiddleware[ReviveConditionFormat]

// DeleteTriggerFormat trigger activo o inactivo a eliminar (STATUS-DEAD)
type DeleteTriggerFormat struct {
	IdTrigger string `json:"idTrigger" validate:"required,mongodb"`
}

var DeleteTriggerFormatValidate = common.FormatValidateMiddleware[DeleteTriggerFormat]

// ReviveTriggerFormat trigger eliminado a revivir
type ReviveTriggerFormat struct {
	IdTrigger string `json:"idTrigger" validate:"required,mongodb"`
}

var ReviveTriggerFormatValidate = common.FormatValidateMiddleware[ReviveTriggerFormat]

// ---------- Portfolio ----------

// CreatePortfolioFormat datos para crear un portfolio. El tag no se puede repetir entre los portfolios del usuario
type CreatePortfolioFormat struct {
	Tag         string `json:"tag" validate:"required,max=64"`
	Name        string `json:"name" validate:"required,max=100"`
	Description string `json:"description" validate:"omitempty,max=1000"`
}

var CreatePortfolioFormatValidate = common.FormatValidateMiddleware[CreatePortfolioFormat]

// UpdatePortfolioFormat portfolio a actualizar y sus nuevos datos (mismas reglas que CreatePortfolioFormat)
type UpdatePortfolioFormat struct {
	IdPortfolio string `json:"idPortfolio" validate:"required,mongodb"`
	Tag         string `json:"tag" validate:"required,max=64"`
	Name        string `json:"name" validate:"required,max=100"`
	Description string `json:"description" validate:"omitempty,max=1000"`
}

var UpdatePortfolioFormatValidate = common.FormatValidateMiddleware[UpdatePortfolioFormat]

// DeletePortfolioFormat portfolio a borrar junto con sus transacciones
type DeletePortfolioFormat struct {
	IdPortfolio string `json:"idPortfolio" validate:"required,mongodb"`
}

var DeletePortfolioFormatValidate = common.FormatValidateMiddleware[DeletePortfolioFormat]

// CreatePortfolioTransactionFormat datos de una transaccion. Las reglas que dependen del tipo (que campos lleva cada
// uno) se validan en models.NewPortfolioTransactionModel porque aqui solo se conoce el id del tipo
type CreatePortfolioTransactionFormat struct {
	IdPortfolio       string    `json:"idPortfolio" validate:"required,mongodb"`
	IdTypeTransaction string    `json:"idTypeTransaction" validate:"required,mongodb"`
	IdAsset           string    `json:"idAsset" validate:"omitempty,mongodb"`
	IdOpportunity     string    `json:"idOpportunity" validate:"omitempty,mongodb"`
	Quantity          float64   `json:"quantity" validate:"gte=0"`
	UnitPrice         float64   `json:"unitPrice" validate:"gte=0"`
	Value             float64   `json:"value" validate:"gte=0"`
	Fee               float64   `json:"fee" validate:"gte=0"`
	ExecutedAt        time.Time `json:"executedAt" validate:"required"`
	Comment           string    `json:"comment" validate:"omitempty,max=1000"`
}

var CreatePortfolioTransactionFormatValidate = common.FormatValidateMiddleware[CreatePortfolioTransactionFormat]

// UpdatePortfolioTransactionFormat transaccion a reemplazar y todos sus nuevos datos (mismas reglas que
// CreatePortfolioTransactionFormat). El portfolio no cambia
type UpdatePortfolioTransactionFormat struct {
	IdTransaction     string    `json:"idTransaction" validate:"required,mongodb"`
	IdTypeTransaction string    `json:"idTypeTransaction" validate:"required,mongodb"`
	IdAsset           string    `json:"idAsset" validate:"omitempty,mongodb"`
	IdOpportunity     string    `json:"idOpportunity" validate:"omitempty,mongodb"`
	Quantity          float64   `json:"quantity" validate:"gte=0"`
	UnitPrice         float64   `json:"unitPrice" validate:"gte=0"`
	Value             float64   `json:"value" validate:"gte=0"`
	Fee               float64   `json:"fee" validate:"gte=0"`
	ExecutedAt        time.Time `json:"executedAt" validate:"required"`
	Comment           string    `json:"comment" validate:"omitempty,max=1000"`
}

var UpdatePortfolioTransactionFormatValidate = common.FormatValidateMiddleware[UpdatePortfolioTransactionFormat]

// DeletePortfolioTransactionFormat transaccion a borrar
type DeletePortfolioTransactionFormat struct {
	IdTransaction string `json:"idTransaction" validate:"required,mongodb"`
}

var DeletePortfolioTransactionFormatValidate = common.FormatValidateMiddleware[DeletePortfolioTransactionFormat]

// ---------- Backtesting ----------

// BacktestDatasetUploadFormat asset y temporalidad del CSV "Export chart data" de TradingView. allowSessionGaps "true"
// acepta huecos entre velas (mercados con sesiones, ej: acciones); por defecto no se aceptan
type BacktestDatasetUploadFormat struct {
	IdAsset                string `form:"idAsset" validate:"required,mongodb"`
	IdCandlestickTimeframe string `form:"idCandlestickTimeframe" validate:"required,mongodb"`
	AllowSessionGaps       string `form:"allowSessionGaps" validate:"omitempty,oneof=true false"`
}

// El CSV llega en el campo "file" (maximo cmm.BacktestDatasetMaxBytes)
var BacktestDatasetUploadFormatValidate = common.FileFormatValidateMiddleware[BacktestDatasetUploadFormat](common.FileUploadConfig{
	Field:      "file",
	MaxBytes:   common.BacktestDatasetMaxBytes,
	Extensions: []string{".csv"},
})

// CreateBacktestRunsFormat triggers a simular sobre un dataset (una corrida por trigger), costos en puntos basicos
// (10 = 0.1%) y origen de los datos de las condiciones
type CreateBacktestRunsFormat struct {
	IdDataset       string   `json:"idDataset" validate:"required,mongodb"`
	IdTriggers      []string `json:"idTriggers" validate:"required,min=1,max=25,unique,dive,mongodb"`
	FeeBps          float64  `json:"feeBps" validate:"gte=0,lte=500"`
	SlippageBps     float64  `json:"slippageBps" validate:"gte=0,lte=500"`
	ConditionSource string   `json:"conditionSource" validate:"required,oneof=AUTO EVALUATIONS_ONLY CURRENT_DATA_ONLY"`
}

var CreateBacktestRunsFormatValidate = common.FormatValidateMiddleware[CreateBacktestRunsFormat]
