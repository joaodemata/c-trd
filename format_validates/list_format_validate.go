package format_validates

import (
	"c_trd/common"
	"encoding/json"
)

// Definimos los format validates co la estructura

type ListOpportunitiesFormat struct {
	IdTrigger string `json:"idTrigger" validate:"required,mongodb"`
	// json.RawMessage garantiza que el contenido sea estrictamente un JSON válido.
	// Si mandan un texto suelto sin comillas o un formato roto, el Unmarshal fallará automáticamente.
	Metadata json.RawMessage `json:"metadatos,omitempty"`
}

var ListOpportunitiesFormatValidate = common.FormatValidateMiddleware[TriggerHookFormat]

// ListCallbacksFormat formato de respuesta de la API seleccionada (ej: GOOGLE_TRENDS_SERIES)
type ListCallbacksFormat struct {
	ResponseFormat string `json:"responseFormat" validate:"required,max=64,uppersnake" in:"query"`
}

var ListCallbacksFormatValidate = common.FormatValidateMiddleware[ListCallbacksFormat]

// ListCatalogsFormat tipo de catalogo a listar (type_catalog, ej: TYPE_ACTION o TYPE_CANDLE_STICK)
type ListCatalogsFormat struct {
	TypeCatalog string `json:"typeCatalog" in:"query" validate:"required,max=64,uppersnake"`
}

var ListCatalogsFormatValidate = common.FormatValidateMiddleware[ListCatalogsFormat]

// ListTriggersFormat filtros propios del listado de triggers, se concatena con cmm.PaginationFormatValidate.
// Sin showReferences solo se listan los triggers activos; con showReferences tambien los inactivos y los reemplazados.
// idReferenceRoot limita el listado a las versiones de un trigger: la raiz y los que la tienen como id_reference_root
type ListTriggersFormat struct {
	TagStatus       string `json:"tagStatus" in:"query" validate:"omitempty,max=64"`
	ShowReferences  bool   `json:"showReferences" in:"query"`
	IdReferenceRoot string `json:"idReferenceRoot" in:"query" validate:"omitempty,mongodb"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListTriggersFormatValidate = common.FormatValidateMiddlewareWithKey[ListTriggersFormat]("filters")

// ListConditionsFormat filtro opcional por status del listado de condiciones, se concatena con
// cmm.PaginationFormatValidate. Se envia idStatus o tagStatus, no ambos; tagStatus es solo para el super usuario
type ListConditionsFormat struct {
	IdStatus  string `json:"idStatus" in:"query" validate:"omitempty,mongodb,excluded_with=TagStatus"`
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,max=64"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListConditionsFormatValidate = common.FormatValidateMiddlewareWithKey[ListConditionsFormat]("filters")

// ListAgentThesesFormat filtros propios del listado de tesis, se concatena con cmm.PaginationFormatValidate.
// tagTypePrivilege separa las tesis del super usuario de las de la empresa de agentes
type ListAgentThesesFormat struct {
	TagStatus        string `json:"tagStatus" in:"query" validate:"omitempty,oneof=THESIS-PENDING THESIS-PROCESSING THESIS-PROCESSED"`
	TagTypePrivilege string `json:"tagTypePrivilege" in:"query" validate:"omitempty,oneof=SUPER_USER AGENT"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListAgentThesesFormatValidate = common.FormatValidateMiddlewareWithKey[ListAgentThesesFormat]("filters")

// ListAgentRunsFormat filtros propios del listado de corridas, se concatena con cmm.PaginationFormatValidate
type ListAgentRunsFormat struct {
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,oneof=RUN-RUNNING RUN-SUCCESS RUN-NEEDS-INPUT RUN-FAILED"`
	IdThesis  string `json:"idThesis" in:"query" validate:"omitempty,mongodb"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListAgentRunsFormatValidate = common.FormatValidateMiddlewareWithKey[ListAgentRunsFormat]("filters")

// ListAgentCompanyRunsFormat filtros propios del listado de corridas de la empresa de agentes, se concatena con
// cmm.PaginationFormatValidate
type ListAgentCompanyRunsFormat struct {
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,oneof=RUN-SUCCESS RUN-FAILED"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListAgentCompanyRunsFormatValidate = common.FormatValidateMiddlewareWithKey[ListAgentCompanyRunsFormat]("filters")

// ListAgentProposalsFormat filtros propios del listado de propuestas de los agentes, se concatena con
// cmm.PaginationFormatValidate
type ListAgentProposalsFormat struct {
	TagType   string `json:"tagType" in:"query" validate:"omitempty,oneof=PROPOSAL-ASSET PROPOSAL-CONDITION-ADJUST PROPOSAL-CONDITION-RETIRE PROPOSAL-CALLBACK PROPOSAL-FEATURE"`
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,oneof=PROPOSAL-PENDING PROPOSAL-APPROVED PROPOSAL-REJECTED PROPOSAL-IMPLEMENTED"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListAgentProposalsFormatValidate = common.FormatValidateMiddlewareWithKey[ListAgentProposalsFormat]("filters")

// ListAgentInstructionsFormat filtros propios del listado de instrucciones del super usuario, se concatena con
// cmm.PaginationFormatValidate
type ListAgentInstructionsFormat struct {
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,oneof=INSTRUCTION-PENDING INSTRUCTION-CONSUMED"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListAgentInstructionsFormatValidate = common.FormatValidateMiddlewareWithKey[ListAgentInstructionsFormat]("filters")

// ListAgentRunRequestsFormat filtros propios del listado de corridas a demanda, se concatena con
// cmm.PaginationFormatValidate
type ListAgentRunRequestsFormat struct {
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,oneof=REQUEST-PENDING REQUEST-RUNNING REQUEST-DONE REQUEST-FAILED"`
	TagFlow   string `json:"tagFlow" in:"query" validate:"omitempty,oneof=REQUEST-FLOW-COMPANY REQUEST-FLOW-AGENTS"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListAgentRunRequestsFormatValidate = common.FormatValidateMiddlewareWithKey[ListAgentRunRequestsFormat]("filters")

// ListPortfolioTransactionsFormat portfolio y filtros propios del listado de transacciones, se concatena con
// cmm.PaginationFormatValidate (startDate y endDate filtran por la fecha de ejecucion)
type ListPortfolioTransactionsFormat struct {
	IdPortfolio        string `json:"idPortfolio" in:"query" validate:"required,mongodb"`
	IdAsset            string `json:"idAsset" in:"query" validate:"omitempty,mongodb"`
	IdOpportunity      string `json:"idOpportunity" in:"query" validate:"omitempty,mongodb"`
	TagTypeTransaction string `json:"tagTypeTransaction" in:"query" validate:"omitempty,oneof=TRANSACTION-BUY TRANSACTION-SELL TRANSACTION-DIVIDEND TRANSACTION-DEPOSIT TRANSACTION-WITHDRAWAL"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListPortfolioTransactionsFormatValidate = common.FormatValidateMiddlewareWithKey[ListPortfolioTransactionsFormat]("filters")

// PortfolioRoiFormat portfolio del que se calcula el ROI
type PortfolioRoiFormat struct {
	IdPortfolio string `json:"idPortfolio" in:"query" validate:"required,mongodb"`
}

var PortfolioRoiFormatValidate = common.FormatValidateMiddleware[PortfolioRoiFormat]

// ListBacktestDatasetsFormat filtros propios del listado de datasets, se concatena con cmm.PaginationFormatValidate
type ListBacktestDatasetsFormat struct {
	IdAsset string `json:"idAsset" in:"query" validate:"omitempty,mongodb"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListBacktestDatasetsFormatValidate = common.FormatValidateMiddlewareWithKey[ListBacktestDatasetsFormat]("filters")

// ListBacktestRunsFormat filtros propios del listado de corridas de backtest, se concatena con cmm.PaginationFormatValidate
type ListBacktestRunsFormat struct {
	TagStatus string `json:"tagStatus" in:"query" validate:"omitempty,oneof=BACKTEST-QUEUED BACKTEST-RUNNING BACKTEST-SUCCESS BACKTEST-FAILED"`
	IdTrigger string `json:"idTrigger" in:"query" validate:"omitempty,mongodb"`
	IdDataset string `json:"idDataset" in:"query" validate:"omitempty,mongodb"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListBacktestRunsFormatValidate = common.FormatValidateMiddlewareWithKey[ListBacktestRunsFormat]("filters")

// GetBacktestRunFormat corrida de backtest a consultar con sus operaciones
type GetBacktestRunFormat struct {
	IdRun string `json:"idRun" in:"query" validate:"required,mongodb"`
}

var GetBacktestRunFormatValidate = common.FormatValidateMiddleware[GetBacktestRunFormat]

// ListUsersFormat filtro opcional por privilegio del listado de usuarios, se concatena con cmm.PaginationFormatValidate
type ListUsersFormat struct {
	TagPrivilege string `json:"tagPrivilege" in:"query" validate:"omitempty,oneof=SUPER_USER GENERIC_USER AGENT"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListUsersFormatValidate = common.FormatValidateMiddlewareWithKey[ListUsersFormat]("filters")

// ListNotificationsFormat filtros propios del listado de todas las notificaciones (super usuario), se concatena con
// cmm.PaginationFormatValidate: search filtra por el mensaje y startDate y endDate por la fecha de creacion
type ListNotificationsFormat struct {
	Username           string `json:"username" in:"query" validate:"omitempty,max=32"`
	IdTypeNotification string `json:"idTypeNotification" in:"query" validate:"omitempty,mongodb"`
	IdStatus           string `json:"idStatus" in:"query" validate:"omitempty,mongodb"`
}

// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
var ListNotificationsFormatValidate = common.FormatValidateMiddlewareWithKey[ListNotificationsFormat]("filters")

// AgentSnapshotFormat ventana de los resumenes del snapshot de la empresa de agentes (señales, rendimiento e historial):
// cuantos dias hacia atras desde ahora
type AgentSnapshotFormat struct {
	Days int `json:"days" in:"query" validate:"required,min=7,max=365"`
}

var AgentSnapshotFormatValidate = common.FormatValidateMiddleware[AgentSnapshotFormat]
