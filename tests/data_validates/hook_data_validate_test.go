package data_validates_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	cmm "c_trd/common"
	dv "c_trd/data_validates"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Un trigger de un agente no dispara oportunidades mientras espera al Financial Judge o la aprobacion
func TestTriggerHookDataValidate_PendingAgentTrigger_Mongo(t *testing.T) {
	tests := []struct {
		name         string
		status       cmm.CatalogStatus
		wantTracking string
	}{
		{"pendiente del agente financiero", cmm.GenericStatusPendingFinancialAgent, "DVHOOK014"},
		{"pendiente de aprobacion", cmm.GenericStatusPendingForApprove, "DVHOOK005"},
		{"no aprobado", cmm.GenericStatusNotApproved, "DVHOOK006"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			idWebhook := primitive.NewObjectID()
			testutil.InsertDocuments(t, models.TriggersModel, bson.M{
				"_id": primitive.NewObjectID(), "id_webhook": idWebhook, "tag": "BTC-AGENTE",
				"id_status": tt.status.ID, "tag_status": tt.status.Tag, "status": tt.status.Name,
				"conditions": bson.A{}, "logical_delete": false,
			})

			payload := fv.TriggerHookFormat{IdWebhook: idWebhook.Hex(), Price: 100}
			req := httptest.NewRequest(http.MethodPost, "/hook/trigger", nil)
			req = cmm.SetInRequestContext(req, "payload", &payload)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			dv.TriggerHookDataValidate(spy).ServeHTTP(rec, req)

			if spy.Called {
				t.Fatalf("el hook acepto un trigger %s", tt.status.Tag)
			}
			if res := testutil.DecodeResponse(t, rec); res.Tracking != tt.wantTracking {
				t.Errorf("tracking = %s, se esperaba %s", res.Tracking, tt.wantTracking)
			}
		})
	}
}
