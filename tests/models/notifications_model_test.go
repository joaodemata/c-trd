package models_test

import (
	"testing"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func validNotificationData() models.NotificationData {
	return models.NotificationData{
		IDUser:      primitive.NewObjectID(),
		Destination: "123456789",
		Message:     "La oportunidad BTC-EMA esta activa",
		DedupKey:    "abc:OPPORTUNITY-ACTIVE",
	}
}

func TestNewNotificationModel(t *testing.T) {
	t.Parallel()

	typeNotification := cmm.NotificationTypeOpportunity
	data := validNotificationData()

	notification, err := models.NewNotificationModel(typeNotification, data)
	testutil.RequireEmptyError(t, err)

	if notification.IDTypeNotification != typeNotification.ID || notification.TagTypeNotification != typeNotification.Tag || notification.NameTypeNotification != typeNotification.Name {
		t.Errorf("tipo de notificacion = %+v", notification)
	}
	if notification.IDUser != data.IDUser || notification.Destination != data.Destination || notification.DedupKey != data.DedupKey {
		t.Errorf("destinatario o llave = %+v", notification)
	}
	if notification.IDStatus != cmm.NotificationStatusPending.ID || notification.TagStatus != cmm.NotificationStatusPending.Tag {
		t.Errorf("status = %s, se esperaba %s", notification.TagStatus, cmm.NotificationStatusPending.Tag)
	}
	if notification.Attempts != 0 || notification.SentAt != nil || notification.ProviderMessageID != nil || notification.ErrorTrackingCode != nil || notification.ErrorDetail != nil {
		t.Errorf("entrega inicial = %+v", notification)
	}
	if notification.Configs == nil {
		t.Errorf("configs = nil, se esperaba {}")
	}
}

func TestNewNotificationModelRejectsMissingData(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mutate func(*models.NotificationData)
		code   string
	}{
		{"sin llave", func(d *models.NotificationData) { d.DedupKey = " " }, "MNOTE001"},
		{"sin mensaje", func(d *models.NotificationData) { d.Message = "" }, "MNOTE002"},
		{"sin destino", func(d *models.NotificationData) { d.Destination = "" }, "MNOTE003"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := validNotificationData()
			tc.mutate(&data)
			_, err := models.NewNotificationModel(cmm.NotificationTypeSystem, data)
			testutil.RequireTrackingCode(t, err, tc.code)
		})
	}
}

// Las notificaciones del frontend no tienen destino externo y nacen enviadas
func TestNewNotificationModelFrontend(t *testing.T) {
	t.Parallel()

	data := validNotificationData()
	data.Destination = ""

	notification, err := models.NewNotificationModel(cmm.NotificationTypeFrontend, data)
	testutil.RequireEmptyError(t, err)

	if notification.TagTypeNotification != cmm.NotificationTypeFrontend.Tag {
		t.Errorf("tipo = %s, se esperaba %s", notification.TagTypeNotification, cmm.NotificationTypeFrontend.Tag)
	}
	if notification.IDStatus != cmm.NotificationStatusSent.ID || notification.TagStatus != cmm.NotificationStatusSent.Tag {
		t.Errorf("status = %s, se esperaba %s", notification.TagStatus, cmm.NotificationStatusSent.Tag)
	}
	if notification.SentAt == nil || !notification.SentAt.Equal(notification.CreatedDate) {
		t.Errorf("sentAt = %v, se esperaba la fecha de creacion %v", notification.SentAt, notification.CreatedDate)
	}
}

// El frontend sigue necesitando mensaje y llave unica
func TestNewNotificationModelFrontendRequiresMessage(t *testing.T) {
	t.Parallel()

	data := validNotificationData()
	data.Destination = ""
	data.Message = ""

	_, err := models.NewNotificationModel(cmm.NotificationTypeFrontend, data)
	testutil.RequireTrackingCode(t, err, "MNOTE002")
}
