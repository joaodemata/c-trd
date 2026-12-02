package format_validates_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestListNotificationsFormatValidate(t *testing.T) {
	t.Parallel()

	idStatus := cmm.NotificationStatusSent.ID.Hex()
	idType := cmm.NotificationTypeFrontend.ID.Hex()

	tests := []struct {
		name     string
		query    string
		wantNext bool
	}{
		{"sin filtros", "", true},
		{"todos los filtros", "?username=jmata&idTypeNotification=" + idType + "&idStatus=" + idStatus, true},
		{"solo username", "?username=jmata", true},
		{"username largo", "?username=" + strings.Repeat("a", 33), false},
		{"tipo que no es ObjectID", "?idTypeNotification=FRONTEND", false},
		{"status que no es ObjectID", "?idStatus=NOTIFICATION-SENT", false},
		{"status aleatorio valido", "?idStatus=" + primitive.NewObjectID().Hex(), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/notifications"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListNotificationsFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}
			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			// Se inyecta en "filters" porque "payload" es de la paginacion
			filters, errCtx := cmm.GetFromRequestContext[*fv.ListNotificationsFormat](spy.Request, "filters")
			testutil.RequireEmptyError(t, errCtx)
			if strings.Contains(tt.query, "username=jmata") && filters.Username != "jmata" {
				t.Errorf("username = %q, se esperaba jmata", filters.Username)
			}
		})
	}
}
