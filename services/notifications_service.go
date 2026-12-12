package services

import (
	"context"
	"time"

	cmm "c_trd/common"
	"c_trd/models"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// CreateNotificationService guarda la notificacion. Si ya existe una con la misma dedup_key (indice unico) el evento ya
// se notifico y no se hace nada
func CreateNotificationService(notification models.NotificationsModelType) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	_, err := models.NotificationsModel.InsertOne(ctx, notification)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return cmm.NewEmptyErrorHandler()
		}

		return cmm.NewErrorHandler(err, "Error guardando la notificacion", cmm.LevelDatabase, "SNOTE001")
	}

	return cmm.NewEmptyErrorHandler()
}

// GetNotificationRecipientsService busca los usuarios activos y no borrados de ids con su configuracion (chat_id de
// telegram). Los que no existen o estan inactivos no se retornan
func GetNotificationRecipientsService(ids []primitive.ObjectID) (map[primitive.ObjectID]models.UsersModelType, *cmm.ErrorHandler) {
	result := make(map[primitive.ObjectID]models.UsersModelType)
	if len(ids) == 0 {
		return result, cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": bson.M{"$in": ids}, "is_active": true, "logical_delete": false}
	opts := options.Find().SetProjection(bson.M{"_id": 1, "config": 1})

	cursor, err := models.UsersModel.Find(ctx, filter, opts)
	if err != nil {
		return result, cmm.NewErrorHandler(err, "Error consultando los destinatarios de las notificaciones", cmm.LevelDatabase, "SNOTE002")
	}
	defer cursor.Close(ctx)

	users := make([]models.UsersModelType, 0)
	if err = cursor.All(ctx, &users); err != nil {
		return result, cmm.NewErrorHandler(err, "Error decodificando los destinatarios de las notificaciones", cmm.LevelDatabase, "SNOTE003")
	}

	for _, user := range users {
		result[user.ID] = user
	}

	return result, cmm.NewEmptyErrorHandler()
}

// GetSuperUserRecipientService busca el super usuario activo (solo existe uno) con su configuracion (chat_id de
// telegram). Si no existe retorna el usuario vacio sin error
func GetSuperUserRecipientService() (models.UsersModelType, *cmm.ErrorHandler) {
	var result models.UsersModelType

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"id_type_privilege": cmm.UserPrivilegeSuperUser.ID, "is_active": true, "logical_delete": false}
	opts := options.FindOne().SetProjection(bson.M{"_id": 1, "config": 1})

	err := models.UsersModel.FindOne(ctx, filter, opts).Decode(&result)
	if err == mongo.ErrNoDocuments {
		return models.UsersModelType{}, cmm.NewEmptyErrorHandler()
	}
	if err != nil {
		return result, cmm.NewErrorHandler(err, "Error consultando el super usuario a notificar", cmm.LevelDatabase, "SNOTE010")
	}

	return result, cmm.NewEmptyErrorHandler()
}

// GetOpportunitiesByStatusService lista las oportunidades no borradas de ids que estan en el status tagStatus
func GetOpportunitiesByStatusService(ids []primitive.ObjectID, tagStatus string) ([]models.OpportunitiesModelType, *cmm.ErrorHandler) {
	result := make([]models.OpportunitiesModelType, 0)
	if len(ids) == 0 {
		return result, cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": bson.M{"$in": ids}, "tag_status": tagStatus, "logical_delete": false}

	cursor, err := models.OpportunitiesModel.Find(ctx, filter)
	if err != nil {
		return result, cmm.NewErrorHandler(err, "Error consultando las oportunidades a notificar", cmm.LevelDatabase, "SNOTE004")
	}
	defer cursor.Close(ctx)

	if err = cursor.All(ctx, &result); err != nil {
		return result, cmm.NewErrorHandler(err, "Error decodificando las oportunidades a notificar", cmm.LevelDatabase, "SNOTE005")
	}

	return result, cmm.NewEmptyErrorHandler()
}

// sendableNotificationsFilter notificaciones con canal externo pendientes o fallidas que aun tienen intentos
func sendableNotificationsFilter() bson.M {
	return bson.M{
		"tag_status": bson.M{"$in": []string{
			cmm.NotificationStatusPending.Tag,
			cmm.NotificationStatusFailed.Tag,
		}},
		"tag_type_notification": bson.M{"$ne": cmm.NotificationTypeFrontend.Tag},
		"attempts":              bson.M{"$lt": cmm.NotificationMaxAttempts},
		"logical_delete":        false,
	}
}

// GetSendableNotificationsService lista las notificaciones por enviar, las mas antiguas primero, hasta limit
func GetSendableNotificationsService(limit int) ([]models.NotificationsModelType, *cmm.ErrorHandler) {
	result := make([]models.NotificationsModelType, 0)

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	opts := options.Find().
		SetLimit(int64(limit)).
		SetSort(bson.D{{Key: "created_date", Value: 1}, {Key: "_id", Value: 1}})

	cursor, err := models.NotificationsModel.Find(ctx, sendableNotificationsFilter(), opts)
	if err != nil {
		return result, cmm.NewErrorHandler(err, "Error consultando las notificaciones por enviar", cmm.LevelDatabase, "SNOTE006")
	}
	defer cursor.Close(ctx)

	if err = cursor.All(ctx, &result); err != nil {
		return result, cmm.NewErrorHandler(err, "Error decodificando las notificaciones por enviar", cmm.LevelDatabase, "SNOTE007")
	}

	return result, cmm.NewEmptyErrorHandler()
}

// MarkNotificationSentService pasa la notificacion a SENT con el id del mensaje en el proveedor y suma el intento
func MarkNotificationSentService(idNotification primitive.ObjectID, providerMessageID string, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := sendableNotificationsFilter()
	filter["_id"] = idNotification

	update := bson.M{
		"$set": bson.M{
			"id_status":           cmm.NotificationStatusSent.ID,
			"tag_status":          cmm.NotificationStatusSent.Tag,
			"status":              cmm.NotificationStatusSent.Name,
			"sent_at":             now,
			"provider_message_id": providerMessageID,
			"error_tracking_code": nil,
			"error_detail":        nil,
			"last_updated_at":     now,
		},
		"$inc": bson.M{"attempts": 1},
	}

	if _, err := models.NotificationsModel.UpdateOne(ctx, filter, update); err != nil {
		return cmm.NewErrorHandler(err, "Error marcando la notificacion como enviada", cmm.LevelDatabase, "SNOTE008")
	}

	return cmm.NewEmptyErrorHandler()
}

// MarkNotificationFailedService pasa la notificacion a FAILED con el error del envio y suma el intento. Se reintenta
// en el siguiente ciclo hasta NotificationMaxAttempts
func MarkNotificationFailedService(idNotification primitive.ObjectID, errorTrackingCode string, errorDetail string, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := sendableNotificationsFilter()
	filter["_id"] = idNotification

	update := bson.M{
		"$set": bson.M{
			"id_status":           cmm.NotificationStatusFailed.ID,
			"tag_status":          cmm.NotificationStatusFailed.Tag,
			"status":              cmm.NotificationStatusFailed.Name,
			"error_tracking_code": errorTrackingCode,
			"error_detail":        errorDetail,
			"last_updated_at":     now,
		},
		"$inc": bson.M{"attempts": 1},
	}

	if _, err := models.NotificationsModel.UpdateOne(ctx, filter, update); err != nil {
		return cmm.NewErrorHandler(err, "Error marcando la notificacion como fallida", cmm.LevelDatabase, "SNOTE009")
	}

	return cmm.NewEmptyErrorHandler()
}
