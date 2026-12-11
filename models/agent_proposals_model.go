package models

import (
	"os"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// AgentProposalsModelType propuesta de la empresa de agentes que no es una tesis (las tesis van a agent_theses): un
// asset nuevo, ajustar o retirar una condicion, un callback o una feature. La crea el usuario agente y el super usuario
// la aprueba o la rechaza con motivo. Aprobarla solo cambia su status: nada se implementa sin aprobacion
type AgentProposalsModelType struct {
	ID primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	// Type (catalogo AGENT_PROPOSAL_TYPE)
	IDType  primitive.ObjectID `bson:"id_type" json:"idType"`
	TagType string             `bson:"tag_type" json:"tagType"`
	Type    string             `bson:"type" json:"type"`
	// Propuesta
	ProposedBy string         `bson:"proposed_by" json:"proposedBy" description:"Rol del agente que la propuso (ej: FINANCIAL_ANALYST)"`
	Title      string         `bson:"title" json:"title"`
	Rationale  string         `bson:"rationale" json:"rationale" description:"Por que se propone"`
	Payload    map[string]any `bson:"payload" json:"payload" description:"Detalle segun el tipo (ej: ticker del asset, parametros nuevos de la condicion)"`
	Evidence   []string       `bson:"evidence" json:"evidence" description:"Datos del snapshot que la respaldan"`
	// Condicion que se ajusta o se retira, null en los otros tipos
	IDCondition *primitive.ObjectID `bson:"id_condition" json:"idCondition" description:"Condicion a ajustar o retirar"`
	// Spec del CTO para las propuestas de codigo, null hasta que la escriba
	Spec *string `bson:"spec" json:"spec" description:"Especificacion tecnica de la propuesta de codigo"`
	// Status (catalogo AGENT_PROPOSAL_STATUS)
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus"`
	Status    string             `bson:"status" json:"status"`
	// Revision del super usuario, null mientras esta pendiente
	ReviewComment *string    `bson:"review_comment" json:"reviewComment" description:"Motivo de la decision del super usuario"`
	ReviewedAt    *time.Time `bson:"reviewed_at" json:"reviewedAt"`
	// Usuario que la creo (agente)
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
var AgentProposalsModel *mongo.Collection

// CONSTRUCTORS

// NewAgentProposalModel crea una propuesta pendiente de revision. payload y evidence nil se guardan vacios
func NewAgentProposalModel(
	proposalType cmm.CatalogStatus,
	proposedBy, title, rationale string,
	payload map[string]any,
	evidence []string,
	idCondition *primitive.ObjectID,
	// --- Usuario ---
	owner RecordOwnerData,
) (AgentProposalsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	if payload == nil {
		payload = map[string]any{}
	}
	if evidence == nil {
		evidence = []string{}
	}

	return AgentProposalsModelType{
		ID:              primitive.NewObjectID(),
		IDType:          proposalType.ID,
		TagType:         proposalType.Tag,
		Type:            proposalType.Name,
		ProposedBy:      proposedBy,
		Title:           title,
		Rationale:       rationale,
		Payload:         payload,
		Evidence:        evidence,
		IDCondition:     idCondition,
		Spec:            nil,
		IDStatus:        cmm.AgentProposalStatusPending.ID,
		TagStatus:       cmm.AgentProposalStatusPending.Tag,
		Status:          cmm.AgentProposalStatusPending.Name,
		ReviewComment:   nil,
		ReviewedAt:      nil,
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

// IsConditionProposal indica si el tipo de propuesta actua sobre una condicion existente (ajustar o retirar)
func IsConditionProposal(tagType string) bool {
	return tagType == cmm.AgentProposalTypeConditionAdjust.Tag || tagType == cmm.AgentProposalTypeConditionRetire.Tag
}
