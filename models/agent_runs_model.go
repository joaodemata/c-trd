package models

import (
	"os"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// AgentRunStep un intento de un agente: su salida (JSON) y los problemas que encontraron las validaciones o el backend
type AgentRunStep struct {
	Agent     string         `bson:"agent" json:"agent" description:"CONDITION_DESIGNER, TRIGGER_COMPOSER, PINE_AUTHOR o FINANCIAL_JUDGE; en agent_company_runs el rol (ej: CEO)"`
	Attempt   int            `bson:"attempt" json:"attempt" description:"Numero de intento del agente, desde 1"`
	Output    map[string]any `bson:"output" json:"output" description:"Salida del agente, {} si no fue un JSON valido"`
	Problems  []string       `bson:"problems" json:"problems" description:"Problemas de la salida, [] si fue aceptada"`
	CreatedAt time.Time      `bson:"created_at" json:"createdAt"`
}

// Entidades que revisa el super usuario (AgentRunReview.Entity)
const (
	AgentRunReviewEntityCondition = "CONDITION"
	AgentRunReviewEntityTrigger   = "TRIGGER"
)

// AgentRunReview revision del super usuario de una condicion o del trigger que creo la corrida. El comentario (obligatorio
// al rechazar) es lo que lee la empresa de agentes para no volver a proponer lo mismo
type AgentRunReview struct {
	Entity     string             `bson:"entity" json:"entity" description:"CONDITION o TRIGGER"`
	IDEntity   primitive.ObjectID `bson:"id_entity" json:"idEntity" description:"Id de la condicion o del trigger"`
	Decision   string             `bson:"decision" json:"decision" description:"APPROVE o REJECT"`
	Comment    string             `bson:"comment" json:"comment" description:"Motivo de la decision, obligatorio al rechazar"`
	ReviewedAt time.Time          `bson:"reviewed_at" json:"reviewedAt"`
}

// AgentRunsModelType corrida de los agentes sobre una tesis. La crea el usuario agente al tomar la tesis y la cierra
// al terminar; el super usuario la revisa junto con las condiciones y el trigger que quedaron pendientes
type AgentRunsModelType struct {
	ID       primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	IDThesis primitive.ObjectID `bson:"id_thesis" json:"idThesis"`
	// Copia de la tesis al momento de la corrida
	Thesis    string             `bson:"thesis" json:"thesis"`
	IDAsset   primitive.ObjectID `bson:"id_asset" json:"idAsset"`
	TagAsset  string             `bson:"tag_asset" json:"tagAsset"`
	Asset     string             `bson:"asset" json:"asset"`
	IDAction  primitive.ObjectID `bson:"id_action" json:"idAction"`
	TagAction string             `bson:"tag_action" json:"tagAction"`
	Action    string             `bson:"action" json:"action"`
	// Status (catalogo AGENT_RUN_STATUS)
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus"`
	Status    string             `bson:"status" json:"status"`
	// Resultado
	Steps        []AgentRunStep       `bson:"steps" json:"steps" description:"Intentos de cada agente, [] hasta que termine"`
	IDConditions []primitive.ObjectID `bson:"id_conditions" json:"idConditions" description:"Condiciones creadas en la corrida"`
	IDTrigger    *primitive.ObjectID  `bson:"id_trigger" json:"idTrigger" description:"Trigger creado, null si no se creo"`
	Error        *string              `bson:"error" json:"error" description:"Razon por la que fallo, null si no fallo"`
	StartedAt    time.Time            `bson:"started_at" json:"startedAt"`
	FinishedAt   *time.Time           `bson:"finished_at" json:"finishedAt" description:"null mientras esta en ejecucion"`
	Reviews      []AgentRunReview     `bson:"reviews" json:"reviews" description:"Revisiones del super usuario de lo que creo la corrida"`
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

// AgentJudgeQueueItem trigger que espera al Financial Judge con la corrida de los agentes que lo creo y su ultimo
// backtest (GET /list/agent_judge_queue). Run es null si ninguna corrida apunta al trigger y Backtest si aun no se
// encolo ninguno (no hay dataset de su asset y temporalidad)
type AgentJudgeQueueItem struct {
	Trigger  TriggersModelType      `json:"trigger"`
	Run      *AgentRunsModelType    `json:"run"`
	Backtest *BacktestRunsModelType `json:"backtest"`
}

// Model pointer
var AgentRunsModel *mongo.Collection

// CONSTRUCTORS

// NewAgentRunReview crea la revision del super usuario de una condicion o un trigger de la corrida
func NewAgentRunReview(entity string, idEntity primitive.ObjectID, decision, comment string, now time.Time) (AgentRunReview, *cmm.ErrorHandler) {
	return AgentRunReview{
		Entity:     entity,
		IDEntity:   idEntity,
		Decision:   decision,
		Comment:    comment,
		ReviewedAt: now,
	}, cmm.NewEmptyErrorHandler()
}

// NewAgentRunModel crea la corrida en ejecucion de una tesis tomada por el usuario agente
func NewAgentRunModel(thesis AgentThesesModelType, owner RecordOwnerData) (AgentRunsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	return AgentRunsModelType{
		ID:              primitive.NewObjectID(),
		IDThesis:        thesis.ID,
		Thesis:          thesis.Thesis,
		IDAsset:         thesis.IDAsset,
		TagAsset:        thesis.TagAsset,
		Asset:           thesis.Asset,
		IDAction:        thesis.IDAction,
		TagAction:       thesis.TagAction,
		Action:          thesis.Action,
		IDStatus:        cmm.AgentRunStatusRunning.ID,
		TagStatus:       cmm.AgentRunStatusRunning.Tag,
		Status:          cmm.AgentRunStatusRunning.Name,
		Steps:           []AgentRunStep{},
		IDConditions:    []primitive.ObjectID{},
		IDTrigger:       nil,
		Error:           nil,
		StartedAt:       now,
		FinishedAt:      nil,
		Reviews:         []AgentRunReview{},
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
