package data_validates_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	cmm "c_trd/common"
	dv "c_trd/data_validates"
	fv "c_trd/format_validates"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Solo se prueban los casos que no consultan MongoDB: propuestas que no actuan sobre una condicion y los errores de
// idCondition que se detectan antes de buscarla
func TestCreateAgentProposalDataValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		payload      fv.CreateAgentProposalFormat
		wantNext     bool
		wantTracking string
	}{
		{name: "callback sin condicion", payload: fv.CreateAgentProposalFormat{TagType: cmm.AgentProposalTypeCallback.Tag}, wantNext: true},
		{name: "asset sin condicion", payload: fv.CreateAgentProposalFormat{TagType: cmm.AgentProposalTypeAsset.Tag}, wantNext: true},
		{name: "feature con condicion", payload: fv.CreateAgentProposalFormat{TagType: cmm.AgentProposalTypeFeature.Tag, IdCondition: primitive.NewObjectID().Hex()}, wantTracking: "DVOPR095"},
		{name: "ajustar sin condicion", payload: fv.CreateAgentProposalFormat{TagType: cmm.AgentProposalTypeConditionAdjust.Tag}, wantTracking: "DVOPR096"},
		{name: "retirar sin condicion", payload: fv.CreateAgentProposalFormat{TagType: cmm.AgentProposalTypeConditionRetire.Tag}, wantTracking: "DVOPR096"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			payload := tt.payload
			req := httptest.NewRequest(http.MethodPost, "/operation/create/agent_proposal", nil)
			req = cmm.SetInRequestContext(req, "payload", &payload)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			dv.CreateAgentProposalDataValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}
			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != tt.wantTracking {
					t.Errorf("tracking = %s, se esperaba %s", res.Tracking, tt.wantTracking)
				}
				return
			}

			// Las propuestas que no actuan sobre una condicion la dejan en nil
			idCondition, errCtx := cmm.GetFromRequestContext[*primitive.ObjectID](spy.Request, "proposalCondition")
			testutil.RequireEmptyError(t, errCtx)
			if idCondition != nil {
				t.Errorf("proposalCondition = %v, se esperaba nil", idCondition)
			}
		})
	}
}
