package models

import (
	"os"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// AgentCompanyIdea resumen de una idea de un analista. La idea completa (evidencia, payload) queda en el paso del analista
type AgentCompanyIdea struct {
	IdeaID     string `bson:"idea_id" json:"ideaId" description:"<ROL>-<n>, el id con el que la referencia el CEO"`
	Role       string `bson:"role" json:"role" description:"Analista que la propuso (ej: MACROECONOMIST)"`
	Kind       string `bson:"kind" json:"kind" description:"THESIS o un tag de AGENT_PROPOSAL_TYPE"`
	Title      string `bson:"title" json:"title"`
	Rationale  string `bson:"rationale" json:"rationale"`
	Confidence string `bson:"confidence" json:"confidence" description:"LOW, MEDIUM o HIGH"`
}

// AgentCompanyDiscard idea que el CEO descarto y por que
type AgentCompanyDiscard struct {
	IdeaID string `bson:"idea_id" json:"ideaId"`
	Reason string `bson:"reason" json:"reason"`
}

// AgentCompanyRunsModelType corrida semanal de la empresa de agentes (analistas y CEO). El usuario agente la registra una
// sola vez, al terminar; las tesis y propuestas que creo viven en sus colecciones y aqui solo quedan sus ids
type AgentCompanyRunsModelType struct {
	ID primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	// Status (catalogo AGENT_RUN_STATUS: RUN-SUCCESS si el CEO dio una salida valida, RUN-FAILED si no)
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus"`
	Status    string             `bson:"status" json:"status"`
	// Resultado
	Memo        string                `bson:"memo" json:"memo" description:"Memo semanal del CEO, vacio si la corrida fallo"`
	Ideas       []AgentCompanyIdea    `bson:"ideas" json:"ideas" description:"Ideas de los analistas que recibio el CEO"`
	Discarded   []AgentCompanyDiscard `bson:"discarded" json:"discarded" description:"Ideas que descarto el CEO"`
	IDTheses    []primitive.ObjectID  `bson:"id_theses" json:"idTheses" description:"Tesis creadas en agent_theses"`
	IDProposals []primitive.ObjectID  `bson:"id_proposals" json:"idProposals" description:"Propuestas creadas en agent_proposals"`
	Errors      []string              `bson:"errors" json:"errors" description:"Analistas que fallaron y lo que c-trd no acepto, [] si no hubo"`
	Steps       []AgentRunStep        `bson:"steps" json:"steps" description:"Intentos de cada analista y del CEO"`
	StartedAt   time.Time             `bson:"started_at" json:"startedAt"`
	FinishedAt  time.Time             `bson:"finished_at" json:"finishedAt"`
	// Usuario agente que la ejecuto
	RecordOwnerData `bson:",inline"`

	// Common
	LastUpdatedAt time.Time `bson:"last_updated_at" json:"lastUpdatedAt" description:"Ultima Actualizacion"`
	CreatedDate   time.Time `bson:"created_date" json:"createdDate" description:"Fecha de Creacion"`
	LogicalDelete bool      `bson:"logical_delete" json:"-" description:"Borrado Logico"`
	CoreDB        string    `bson:"core_db" json:"-" description:"Nombre del Core de Base de datos que hizo el registro"`
	CoreVersion   string    `bson:"core_version" json:"-" description:"Version del Core"`
	UserDB        string    `bson:"user_db" json:"-" description:"Usuario de Base de datos que hizo el registro"`
	SchemaDB      string    `bson:"schema_db" json:"-" description:"Versionado de la Base de datos"`
}

// Model pointer
var AgentCompanyRunsModel *mongo.Collection

// CONSTRUCTORS

// AgentCompanyRunData resultado de la corrida. Las listas nil se guardan vacias
type AgentCompanyRunData struct {
	Memo        string
	Ideas       []AgentCompanyIdea
	Discarded   []AgentCompanyDiscard
	IDTheses    []primitive.ObjectID
	IDProposals []primitive.ObjectID
	Errors      []string
	Steps       []AgentRunStep
	StartedAt   time.Time
}

// NewAgentCompanyRunModel crea la corrida ya terminada de la empresa de agentes
func NewAgentCompanyRunModel(status cmm.CatalogStatus, data AgentCompanyRunData, owner RecordOwnerData) (AgentCompanyRunsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	return AgentCompanyRunsModelType{
		ID:              primitive.NewObjectID(),
		IDStatus:        status.ID,
		TagStatus:       status.Tag,
		Status:          status.Name,
		Memo:            data.Memo,
		Ideas:           emptyIfNil(data.Ideas),
		Discarded:       emptyIfNil(data.Discarded),
		IDTheses:        emptyIfNil(data.IDTheses),
		IDProposals:     emptyIfNil(data.IDProposals),
		Errors:          emptyIfNil(data.Errors),
		Steps:           emptyIfNil(data.Steps),
		StartedAt:       data.StartedAt.UTC(),
		FinishedAt:      now,
		RecordOwnerData: owner,

		// Auditoría
		CoreDB:      os.Getenv("JM_CTRD_MDB_NAME"),
		CoreVersion: "1.0.0", // TODO: poner version
		UserDB:      os.Getenv("JM_CTRD_MDB_USER"),
		SchemaDB:    "1.0.0", // TODO: mejorar estructura

		CreatedDate:   now,
		LastUpdatedAt: now,
		LogicalDelete: false,
	}, cmm.NewEmptyErrorHandler()
}

// emptyIfNil lista vacia en vez de nil, para que se guarde [] y no null
func emptyIfNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}
