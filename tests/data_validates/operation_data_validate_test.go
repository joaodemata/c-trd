package data_validates_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmm "c_trd/common"
	dv "c_trd/data_validates"
	fv "c_trd/format_validates"
	"c_trd/models"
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

// Las señales del backtest salen de ejecutar el pine_code: un trigger sin codigo no se puede encolar
func TestCreateBacktestRunsDataValidate_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	idAsset := primitive.NewObjectID()
	idTimeframe := primitive.NewObjectID()
	dataset := models.BacktestDatasetsModelType{ID: primitive.NewObjectID(), IDAsset: idAsset, TagAsset: "BTC", IDCandlestickTimeframe: idTimeframe, TagCandlestickTimeframe: "1-DAY"}
	code := "//@version=6\nindicator(\"x\")"
	withCode := models.TriggersModelType{ID: primitive.NewObjectID(), Tag: "BTC-CON-PINE", IDAsset: idAsset, IDCandlestickTimeframe: idTimeframe, TagAction: cmm.ActionTagBuy, MaxCandlestickQty: 5, PineCode: &code}
	withoutCode := withCode
	withoutCode.ID = primitive.NewObjectID()
	withoutCode.Tag = "BTC-SIN-PINE"
	withoutCode.PineCode = nil
	testutil.InsertDocuments(t, models.BacktestDatasetsModel, dataset)
	testutil.InsertDocuments(t, models.TriggersModel, withCode, withoutCode)

	run := func(idTriggers ...primitive.ObjectID) (*testutil.NextSpy, cmm.APIResponse) {
		ids := make([]string, len(idTriggers))
		for i, id := range idTriggers {
			ids[i] = id.Hex()
		}
		payload := fv.CreateBacktestRunsFormat{IdDataset: dataset.ID.Hex(), IdTriggers: ids, ConditionSource: cmm.BacktestConditionSourceAuto}
		req := httptest.NewRequest(http.MethodPost, "/operation/backtest/create_runs", nil)
		req = cmm.SetInRequestContext(req, "payload", &payload)
		rec := httptest.NewRecorder()
		spy := &testutil.NextSpy{}
		dv.CreateBacktestRunsDataValidate(spy).ServeHTTP(rec, req)
		if spy.Called {
			return spy, cmm.APIResponse{}
		}
		return spy, testutil.DecodeResponse(t, rec)
	}

	if spy, res := run(withCode.ID); !spy.Called {
		t.Fatalf("el trigger con pine_code no paso: %+v", res)
	}

	spy, res := run(withCode.ID, withoutCode.ID)
	if spy.Called || res.Tracking != "DVOPR074" {
		t.Fatalf("next llamado = %v, tracking = %s; se esperaba DVOPR074", spy.Called, res.Tracking)
	}
	problems, _ := res.Data.([]any)
	if len(problems) != 1 || !strings.Contains(fmt.Sprint(problems[0]), "BTC-SIN-PINE: el trigger no tiene pine_code") {
		t.Errorf("problemas = %v, se esperaba solo el del trigger sin pine_code", res.Data)
	}
}
