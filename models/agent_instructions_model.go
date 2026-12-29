package models

import (
	"os"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// AgentInstructionsModelType instruccion o idea del super usuario para la empresa de agentes. No inicia ninguna corrida:
// la siguiente corrida de la empresa (la del jueves o una a demanda) la lee en el snapshot como contexto y, si termina
// bien, la marca como consumida
type AgentInstructionsModelType struct {
	ID          primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	Instruction string             `bson:"instruction" json:"instruction" description:"Instruccion o idea en texto libre"`
	// Status (catalogo AGENT_INSTRUCTION_STATUS)
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus"`
	Status    string             `bson:"status" json:"status"`
	// Corrida de la empresa que la leyo, null mientras esta pendiente
	IDCompanyRun *primitive.ObjectID `bson:"id_company_run" json:"idCompanyRun" description:"Corrida de la empresa que la leyo"`
	ConsumedAt   *time.Time          `bson:"consumed_at" json:"consumedAt"`
	// Usuario que la creo (super usuario)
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
var AgentInstructionsModel *mongo.Collection

// CONSTRUCTORS

// NewAgentInstructionModel crea una instruccion pendiente para la empresa de agentes
func NewAgentInstructionModel(instruction string, owner RecordOwnerData) (AgentInstructionsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	return AgentInstructionsModelType{
		ID:              primitive.NewObjectID(),
		Instruction:     instruction,
		IDStatus:        cmm.AgentInstructionStatusPending.ID,
		TagStatus:       cmm.AgentInstructionStatusPending.Tag,
		Status:          cmm.AgentInstructionStatusPending.Name,
		IDCompanyRun:    nil,
		ConsumedAt:      nil,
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
