package models

import (
	"os"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// AgentRunRequestsModelType corrida a demanda que pide el super usuario: la empresa de agentes o los agentes de las
// tesis. La API solo la deja pendiente; el agent_runner del host (cron con -poll) la toma, ejecuta el flujo con
// claude -p y la cierra. Maximo cmm.AgentRunRequestsPerDay por ventana y una pendiente o en ejecucion por flujo
type AgentRunRequestsModelType struct {
	ID primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	// Flujo (catalogo AGENT_REQUEST_FLOW)
	IDFlow  primitive.ObjectID `bson:"id_flow" json:"idFlow"`
	TagFlow string             `bson:"tag_flow" json:"tagFlow"`
	Flow    string             `bson:"flow" json:"flow"`
	// Instruccion que se envio junto con el pedido (solo en el flujo de la empresa), null si no hay
	IDInstruction *primitive.ObjectID `bson:"id_instruction" json:"idInstruction" description:"Instruccion creada con el pedido"`
	// Status (catalogo AGENT_REQUEST_STATUS)
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus"`
	Status    string             `bson:"status" json:"status"`
	// Ejecucion: null hasta que el runner la toma y la cierra
	StartedAt  *time.Time `bson:"started_at" json:"startedAt"`
	FinishedAt *time.Time `bson:"finished_at" json:"finishedAt"`
	Error      *string    `bson:"error" json:"error" description:"Motivo si fallo"`
	// Usuario que la pidio (super usuario)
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
var AgentRunRequestsModel *mongo.Collection

// CONSTRUCTORS

// NewAgentRunRequestModel crea un pedido de corrida pendiente. idInstruction es la instruccion enviada con el pedido
func NewAgentRunRequestModel(flow cmm.CatalogStatus, idInstruction *primitive.ObjectID, owner RecordOwnerData) (AgentRunRequestsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	return AgentRunRequestsModelType{
		ID:              primitive.NewObjectID(),
		IDFlow:          flow.ID,
		TagFlow:         flow.Tag,
		Flow:            flow.Name,
		IDInstruction:   idInstruction,
		IDStatus:        cmm.AgentRequestStatusPending.ID,
		TagStatus:       cmm.AgentRequestStatusPending.Tag,
		Status:          cmm.AgentRequestStatusPending.Name,
		StartedAt:       nil,
		FinishedAt:      nil,
		Error:           nil,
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
