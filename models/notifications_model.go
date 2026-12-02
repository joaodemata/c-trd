package models

import (
	"fmt"
	"os"
	"strings"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// NotificationsModelType registro de cada mensaje enviado (o por enviar) a un usuario. El tipo de notificacion
// (catalogo TYPE_NOTIFICATION) dice que lo origino y el destino es una copia del dato del usuario al momento del envio
// (ej: chat_id de telegram), asi el registro no cambia si el usuario actualiza su configuracion
type NotificationsModelType struct {
	ID primitive.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`

	// Tipo de notificacion (origen)
	IDTypeNotification   primitive.ObjectID `bson:"id_type_notification" json:"idTypeNotification" description:"Id del tipo de notificacion"`
	TagTypeNotification  string             `bson:"tag_type_notification" json:"tagTypeNotification" description:"Tag del tipo de notificacion"`
	NameTypeNotification string             `bson:"name_type_notification" json:"nameTypeNotification" description:"Nombre del tipo de notificacion"`

	// Destinatario
	IDUser      primitive.ObjectID `bson:"id_user" json:"idUser" description:"Usuario al que se envia la notificacion"`
	Destination string             `bson:"destination" json:"-" description:"Copia del destino al momento del envio (ej: chat_id de telegram)"`

	Message string         `bson:"message" json:"message" description:"Mensaje de la notificacion"`
	Comment string         `bson:"comment,omitempty" json:"comment,omitempty" description:"Comentario"`
	Configs map[string]any `bson:"configs" json:"configs" description:"Objeto con configuraciones varias, {} si no tiene"`

	// Evita enviar dos veces el mismo mensaje (ej: <idOpportunity>:OPPORTUNITY-ACTIVE). Indice unico
	DedupKey string `bson:"dedup_key" json:"-" description:"Llave unica del evento que genero la notificacion"`

	// Status
	IDStatus  primitive.ObjectID `bson:"id_status" json:"idStatus"`
	TagStatus string             `bson:"tag_status" json:"tagStatus" description:"Tag del status de la notificacion"`
	Status    string             `bson:"status" json:"status"`

	// Entrega
	Attempts          int        `bson:"attempts" json:"attempts" description:"Intentos de envio realizados"`
	SentAt            *time.Time `bson:"sent_at" json:"sentAt" description:"Fecha en la que se envio, null si no se ha enviado"`
	ProviderMessageID *string    `bson:"provider_message_id" json:"providerMessageId" description:"Id del mensaje en el proveedor (ej: message_id de telegram), null si no se ha enviado"`
	ErrorTrackingCode *string    `bson:"error_tracking_code" json:"errorTrackingCode" description:"Tracking code del ultimo error, null si no fallo"`
	ErrorDetail       *string    `bson:"error_detail" json:"errorDetail" description:"Descripcion del ultimo error que devolvio el proveedor, null si no fallo"`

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
var NotificationsModel *mongo.Collection

// CONSTRUCTORS

// NotificationData datos del mensaje a enviar. Destination es el destino del usuario en el canal (ej: chat_id)
type NotificationData struct {
	IDUser      primitive.ObjectID
	Destination string
	Message     string
	DedupKey    string
	Comment     string
}

// NewNotificationModel crea la notificacion en status pendiente, sin intentos ni datos de entrega. Las de tipo
// FRONTEND no tienen destino externo: nacen enviadas (sent_at es la fecha de creacion) porque el frontend las consulta
func NewNotificationModel(typeNotification cmm.CatalogStatus, data NotificationData) (NotificationsModelType, *cmm.ErrorHandler) {
	var notification NotificationsModelType

	if strings.TrimSpace(data.DedupKey) == "" {
		return notification, cmm.NewErrorHandler(fmt.Errorf("dedup_key vacio"), "La notificacion necesita una llave unica", cmm.LevelError, "MNOTE001")
	}
	if strings.TrimSpace(data.Message) == "" {
		return notification, cmm.NewErrorHandler(fmt.Errorf("message vacio"), "La notificacion necesita un mensaje", cmm.LevelError, "MNOTE002")
	}
	isFrontend := typeNotification.ID == cmm.NotificationTypeFrontend.ID
	if !isFrontend && strings.TrimSpace(data.Destination) == "" {
		return notification, cmm.NewErrorHandler(fmt.Errorf("destination vacio"), "El usuario no tiene destino configurado para recibir notificaciones", cmm.LevelError, "MNOTE003")
	}

	now := time.Now().UTC()

	status := cmm.NotificationStatusPending
	var sentAt *time.Time
	if isFrontend {
		status = cmm.NotificationStatusSent
		sentAt = &now
	}

	return NotificationsModelType{
		ID:                   primitive.NewObjectID(),
		IDTypeNotification:   typeNotification.ID,
		TagTypeNotification:  typeNotification.Tag,
		NameTypeNotification: typeNotification.Name,
		IDUser:               data.IDUser,
		Destination:          data.Destination,
		Message:              data.Message,
		Comment:              data.Comment,
		Configs:              map[string]any{},
		DedupKey:             data.DedupKey,

		IDStatus:  status.ID,
		TagStatus: status.Tag,
		Status:    status.Name,

		Attempts:          0,
		SentAt:            sentAt,
		ProviderMessageID: nil,
		ErrorTrackingCode: nil,
		ErrorDetail:       nil,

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

// NotificationsFilterData filtros ya validados del listado de notificaciones. Los valores en cero no filtran
type NotificationsFilterData struct {
	IDUser              primitive.ObjectID
	TagTypeNotification string
	IDStatus            primitive.ObjectID
}
