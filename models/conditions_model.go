package models

import (
	cmm "c_trd/common"
	"c_trd/providers"
	"fmt"
	"os"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type ConditionsModelType struct {
	ID           primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	Tag          string             `bson:"tag" json:"tag"`
	Name         string             `bson:"name" json:"name"`
	Description  string             `bson:"description" json:"description"`
	IDProvider   primitive.ObjectID `bson:"id_provider" json:"idProvider"`
	NameProvider string             `bson:"name_provider" json:"nameProvider"`

	// Type condition
	IDTypeCondition   primitive.ObjectID `bson:"id_type_condition" json:"idTypeCondition"`
	NameTypeCondition string             `bson:"name_type_condition" json:"nameTypeCondition"`
	TagTypeCondition  string             `bson:"tag_type_condition" json:"tagTypeCondition"`

	// Metadata y http_request no se envian al frontend (json:"-")
	// Si Metadata es nil en Go, se guardará como null en la base de datos, siempre debe ser un objeto asi sea vacio
	Metadata interface{} `bson:"metadata" json:"-" description:"Objeto con datos a guardar para data analisis"`

	// --- CAMPOS DE EJECUCIÓN Y WEBHOOKS ---
	IsWebhookOnly bool `bson:"is_webhook_only" json:"isWebhookOnly" description:"Indica si el status solo cambia por webhook"`
	// Id que recibe el hook de condiciones. Solo se envia al frontend al dueño de la condicion o al super usuario
	// (el listado lo limpia para el resto); omitzero lo omite cuando esta vacio
	IDWebhook primitive.ObjectID `bson:"id_webhook" json:"idWebhook,omitzero" description:"Id que recibe el hook de condiciones"`
	// Codigo de Pine (TradingView) que llama al hook de condiciones, solo en condiciones de webhook (null en las de
	// cronjob). Lleva el id_webhook dentro, asi que el listado lo oculta igual que id_webhook; omitempty lo omite si es null
	PineCode *string `bson:"pine_code" json:"pineCode,omitempty" description:"Codigo de pine que llama al hook de la condicion"`

	// Cronjob: proxima evaluacion y frecuencia. Webhook: next_execution_at es cuando vence el status activo si el hook no
	// lo vuelve a confirmar (last_executed_at + interval_seconds) y last_executed_at la ultima llamada del hook
	NextExecutionAt *time.Time `bson:"next_execution_at" json:"nextExecutionAt" description:"Momento en el que el cronjob debe evaluar esta condición"`
	IntervalSeconds *int       `bson:"interval_seconds" json:"intervalSeconds" description:"Frecuencia de actualización en segundos"`
	LastExecutedAt  *time.Time `bson:"last_executed_at" json:"lastExecutedAt" description:"Última vez que se evaluó la condición"`
	FailedAttempts  int        `bson:"failed_attempts" json:"failedAttempts" description:"Evaluaciones fallidas seguidas, vuelve a 0 al evaluarse correctamente"`

	IsProcessing bool `bson:"is_processing" json:"isProcessing" description:"Lock optimista para evitar que dos workers procesen el mismo registro"`
	// Data que se pasa a la API (parametros dinamicos. Ej: symbol, pair, currency)
	IDApi            primitive.ObjectID          `bson:"id_api" json:"idApi" description:"Id de la api"`
	HttpRequest      providers.HTTPRequestConfig `bson:"http_request" json:"-" description:"Peticion."`
	CallbackFunction string                      `bson:"callback_function" json:"callbackFunction" description:"Nombre de la función que procesará la respuesta"`
	// Valores de los parametros del callback ya tipados (ej: umbrales). Se guarda {} si no tiene
	ParametersCallback map[string]any `bson:"parameters_callback" json:"parametersCallback" description:"Parametros que recibe el callback"`

	// Status
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus" description:"Tag estatus de la condicion"`
	Status    string             `bson:"status" json:"status"`

	// Usuario que la creo y quienes pueden verla
	RecordOwnerData      `bson:",inline"`
	RecordVisibilityData `bson:",inline"`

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
var ConditionsModel *mongo.Collection

// Helpers

// IsConditionUnusable indica si un trigger no puede usar una condicion con ese status: rechazada o eliminada nunca se
// evalua, asi que la oportunidad nunca pasaria a ACTIVE
func IsConditionUnusable(tagStatus string) bool {
	return tagStatus == cmm.GenericStatusNotApproved.Tag || tagStatus == cmm.GenericStatusDead.Tag
}

// CONSTRUCTORS

// ConditionCronjobData datos con los que el cronjob evalua la condicion
type ConditionCronjobData struct {
	HttpRequest        providers.HTTPRequestConfig
	CallbackFunction   string
	ParametersCallback map[string]any
	IntervalSeconds    int
}

// ConditionTypeData catalogo TYPE_CONDITION que clasifica la condicion
type ConditionTypeData struct {
	ID   primitive.ObjectID
	Tag  string
	Name string
}

// NewConditionModel crea una condicion de cronjob (is_webhook_only false) con status inactivo hasta que se cumpla.
// Se programa para evaluarse en la siguiente ejecucion del cronjob. Metadata y parameters_callback se guardan como objeto vacio
func NewConditionModel(
	// --- Condicion ---
	tag, name, description string,
	// --- Proveedor ---
	idProvider primitive.ObjectID, nameProvider string,
	// --- Tipo de condicion ---
	typeCondition ConditionTypeData,
	idApi primitive.ObjectID,
	// --- Cronjob ---
	cronjob ConditionCronjobData,
	// --- Usuario y visibilidad ---
	owner RecordOwnerData, visibility RecordVisibilityData,
) (ConditionsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	condition := ConditionsModelType{
		ID:                   primitive.NewObjectID(),
		Tag:                  tag,
		Name:                 name,
		Description:          description,
		IDProvider:           idProvider,
		NameProvider:         nameProvider,
		IDTypeCondition:      typeCondition.ID,
		NameTypeCondition:    typeCondition.Name,
		TagTypeCondition:     typeCondition.Tag,
		Metadata:             map[string]any{},
		ParametersCallback:   map[string]any{},
		IsWebhookOnly:        false,
		IDWebhook:            primitive.NewObjectID(),
		IsProcessing:         false,
		FailedAttempts:       0,
		IDApi:                idApi,
		IDStatus:             cmm.GenericStatusInactive.ID,
		TagStatus:            cmm.GenericStatusInactive.Tag,
		Status:               cmm.GenericStatusInactive.Name,
		RecordOwnerData:      owner,
		RecordVisibilityData: recordVisibilityWithAllowedUsers(visibility),

		// Auditoría
		CoreDB:      os.Getenv("JM_CTRD_MDB_NAME"),
		CoreVersion: "1.0.0", // TODO: poner version
		UserDB:      os.Getenv("JM_CTRD_MDB_USER"),
		SchemaDB:    "1.0.0", // TODO: mejorar estructura

		CreatedDate:   now,
		LastUpdatedAt: now,
		LogicalDelete: false,
	}

	if cronjob.IntervalSeconds < cmm.ConditionMinIntervalSeconds {
		return condition, cmm.NewErrorHandler(fmt.Errorf("interval_seconds %d", cronjob.IntervalSeconds), fmt.Sprintf("El intervalo minimo es de %d segundos", cmm.ConditionMinIntervalSeconds), cmm.LevelError, "MCONE001")
	}

	// La crea un agente: el cronjob no la evalua hasta que el super usuario la apruebe
	if IsAgentOwner(owner) {
		condition.IDStatus = cmm.GenericStatusPendingForApprove.ID
		condition.TagStatus = cmm.GenericStatusPendingForApprove.Tag
		condition.Status = cmm.GenericStatusPendingForApprove.Name
	}

	interval := cronjob.IntervalSeconds
	condition.HttpRequest = cronjob.HttpRequest
	condition.CallbackFunction = cronjob.CallbackFunction
	if cronjob.ParametersCallback != nil {
		condition.ParametersCallback = cronjob.ParametersCallback
	}
	condition.IntervalSeconds = &interval
	condition.NextExecutionAt = &now

	return condition, cmm.NewEmptyErrorHandler()
}

// NewWebhookConditionModel crea una condicion is_webhook_only: su status solo cambia por el hook de condiciones, sin
// proveedor, API ni callback. Nace inactiva (o pendiente de aprobacion si la crea un agente) y sin vencimiento
// (next_execution_at null) hasta la primera llamada del hook. intervalSeconds es cuanto dura el status activo sin que el
// hook lo vuelva a confirmar. Metadata y parameters_callback se guardan como objeto vacio. pineCode es opcional (nil
// se guarda como null) y su placeholder {{ID_WEBHOOK}} se reemplaza por el id_webhook de la condicion
func NewWebhookConditionModel(
	// --- Condicion ---
	tag, name, description string,
	// --- Tipo de condicion ---
	typeCondition ConditionTypeData,
	// --- Vencimiento del status activo ---
	intervalSeconds int,
	// --- Codigo que llama al hook ---
	pineCode *string,
	// --- Usuario y visibilidad ---
	owner RecordOwnerData, visibility RecordVisibilityData,
) (ConditionsModelType, *cmm.ErrorHandler) {
	now := time.Now().UTC()

	condition := ConditionsModelType{
		ID:                   primitive.NewObjectID(),
		Tag:                  tag,
		Name:                 name,
		Description:          description,
		IDTypeCondition:      typeCondition.ID,
		NameTypeCondition:    typeCondition.Name,
		TagTypeCondition:     typeCondition.Tag,
		Metadata:             map[string]any{},
		ParametersCallback:   map[string]any{},
		IsWebhookOnly:        true,
		IDWebhook:            primitive.NewObjectID(),
		IsProcessing:         false,
		FailedAttempts:       0,
		IDStatus:             cmm.GenericStatusInactive.ID,
		TagStatus:            cmm.GenericStatusInactive.Tag,
		Status:               cmm.GenericStatusInactive.Name,
		RecordOwnerData:      owner,
		RecordVisibilityData: recordVisibilityWithAllowedUsers(visibility),

		// Auditoría
		CoreDB:      os.Getenv("JM_CTRD_MDB_NAME"),
		CoreVersion: "1.0.0", // TODO: poner version
		UserDB:      os.Getenv("JM_CTRD_MDB_USER"),
		SchemaDB:    "1.0.0", // TODO: mejorar estructura

		CreatedDate:   now,
		LastUpdatedAt: now,
		LogicalDelete: false,
	}

	if intervalSeconds < cmm.ConditionMinIntervalSeconds {
		return condition, cmm.NewErrorHandler(fmt.Errorf("interval_seconds %d", intervalSeconds), fmt.Sprintf("El intervalo minimo es de %d segundos", cmm.ConditionMinIntervalSeconds), cmm.LevelError, "MCONE002")
	}

	// La crea un agente: el hook la rechaza hasta que el super usuario la apruebe
	if IsAgentOwner(owner) {
		condition.IDStatus = cmm.GenericStatusPendingForApprove.ID
		condition.TagStatus = cmm.GenericStatusPendingForApprove.Tag
		condition.Status = cmm.GenericStatusPendingForApprove.Name
	}

	interval := intervalSeconds
	condition.IntervalSeconds = &interval

	if pineCode != nil {
		code := strings.ReplaceAll(*pineCode, cmm.CodeWebhookPlaceholder, condition.IDWebhook.Hex())
		condition.PineCode = &code
	}

	return condition, cmm.NewEmptyErrorHandler()
}
