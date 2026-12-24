package services_test

import (
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/services"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Pruebas con MongoDB: usan testutil.RequireMongo, no pueden ser paralelas porque comparten la base

// mongoNotification notificacion con el tipo, status e intentos enviados
func mongoNotification(typeNotification cmm.CatalogStatus, status cmm.CatalogStatus, attempts int, createdDate time.Time) models.NotificationsModelType {
	id := primitive.NewObjectID()
	return models.NotificationsModelType{
		ID:                  id,
		DedupKey:            id.Hex(),
		TagTypeNotification: typeNotification.Tag,
		IDStatus:            status.ID,
		TagStatus:           status.Tag,
		Status:              status.Name,
		Attempts:            attempts,
		CreatedDate:         createdDate,
	}
}

func TestCreateNotificationService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	// Mismo indice que scripts/create_notification_catalogs.js
	testutil.CreateIndex(t, models.NotificationsModel, mongo.IndexModel{
		Keys:    bson.D{{Key: "dedup_key", Value: 1}},
		Options: options.Index().SetUnique(true),
	})

	notification := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusPending, 0, time.Now().UTC())
	testutil.RequireEmptyError(t, services.CreateNotificationService(notification))

	// El mismo evento otra vez no es error y no se duplica
	again := notification
	again.ID = primitive.NewObjectID()
	testutil.RequireEmptyError(t, services.CreateNotificationService(again))
	if count := testutil.CountDocuments(t, models.NotificationsModel, bson.M{"dedup_key": notification.DedupKey}); count != 1 {
		t.Errorf("notificaciones = %d, se esperaba 1", count)
	}
}

func TestGetSendableNotificationsService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	failed := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusFailed, 1, base.Add(-2*time.Hour))
	pendingOld := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusPending, 0, base.Add(-3*time.Hour))
	pendingNew := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusPending, 0, base.Add(-time.Hour))
	testutil.InsertDocuments(t, models.NotificationsModel,
		pendingNew, failed, pendingOld,
		mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusSent, 1, base.Add(-4*time.Hour)),
		mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusFailed, cmm.NotificationMaxAttempts, base.Add(-4*time.Hour)),
		mongoNotification(cmm.NotificationTypeFrontend, cmm.NotificationStatusPending, 0, base.Add(-4*time.Hour)),
	)

	got, err := services.GetSendableNotificationsService(2)
	testutil.RequireEmptyError(t, err)
	want := []primitive.ObjectID{pendingOld.ID, failed.ID}
	if len(got) != len(want) {
		t.Fatalf("notificaciones = %d, se esperaban %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Errorf("notificacion %d = %s, se esperaba %s (mas antiguas primero)", i, got[i].ID.Hex(), want[i].Hex())
		}
	}
}

func TestMarkNotificationService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("enviada guarda el mensaje y limpia el error", func(t *testing.T) {
		testutil.RequireMongo(t)
		notification := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusFailed, 1, now)
		code := "NTELE001"
		notification.ErrorTrackingCode = &code
		testutil.InsertDocuments(t, models.NotificationsModel, notification)

		testutil.RequireEmptyError(t, services.MarkNotificationSentService(notification.ID, "msg-1", now))

		got := testutil.FindByID[models.NotificationsModelType](t, models.NotificationsModel, notification.ID)
		if got.TagStatus != cmm.NotificationStatusSent.Tag || got.Attempts != 2 || got.ProviderMessageID == nil || *got.ProviderMessageID != "msg-1" || got.ErrorTrackingCode != nil {
			t.Errorf("status = %s, attempts = %d, provider_message_id = %v, error_tracking_code = %v; se esperaban %s, 2, msg-1 y nil",
				got.TagStatus, got.Attempts, got.ProviderMessageID, got.ErrorTrackingCode, cmm.NotificationStatusSent.Tag)
		}
	})

	t.Run("fallida guarda el error y suma el intento", func(t *testing.T) {
		testutil.RequireMongo(t)
		notification := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusPending, 0, now)
		testutil.InsertDocuments(t, models.NotificationsModel, notification)

		testutil.RequireEmptyError(t, services.MarkNotificationFailedService(notification.ID, "NTELE002", "timeout", now))

		got := testutil.FindByID[models.NotificationsModelType](t, models.NotificationsModel, notification.ID)
		if got.TagStatus != cmm.NotificationStatusFailed.Tag || got.Attempts != 1 || got.ErrorTrackingCode == nil || *got.ErrorTrackingCode != "NTELE002" {
			t.Errorf("status = %s, attempts = %d, error_tracking_code = %v; se esperaban %s, 1 y NTELE002",
				got.TagStatus, got.Attempts, got.ErrorTrackingCode, cmm.NotificationStatusFailed.Tag)
		}
	})

	t.Run("ya enviada no se vuelve a marcar", func(t *testing.T) {
		testutil.RequireMongo(t)
		notification := mongoNotification(cmm.NotificationTypeSystem, cmm.NotificationStatusSent, 1, now)
		testutil.InsertDocuments(t, models.NotificationsModel, notification)

		testutil.RequireEmptyError(t, services.MarkNotificationFailedService(notification.ID, "NTELE002", "timeout", now))

		got := testutil.FindByID[models.NotificationsModelType](t, models.NotificationsModel, notification.ID)
		if got.TagStatus != cmm.NotificationStatusSent.Tag || got.Attempts != 1 {
			t.Errorf("status = %s y attempts = %d, se esperaban %s y 1", got.TagStatus, got.Attempts, cmm.NotificationStatusSent.Tag)
		}
	})
}
