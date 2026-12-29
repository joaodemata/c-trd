package data_validates_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cmm "c_trd/common"
	dv "c_trd/data_validates"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/services"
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

func TestJudgeAgentTriggerDataValidate_Mongo(t *testing.T) {
	agent := primitive.NewObjectID()
	other := primitive.NewObjectID()

	// setup inserta el trigger que espera al juez, su corrida y un trigger corregido del agente
	setup := func(t *testing.T, status cmm.CatalogStatus, runOwner primitive.ObjectID, withRun bool) (models.TriggersModelType, models.TriggersModelType, models.TriggersModelType) {
		t.Helper()
		idTrigger := primitive.NewObjectID()
		trigger := models.TriggersModelType{ID: idTrigger, Tag: "BTC-AGENTE-" + idTrigger.Hex(), TagStatus: status.Tag, RecordOwnerData: models.RecordOwnerData{IDUser: agent}}
		corrected := models.TriggersModelType{ID: primitive.NewObjectID(), Tag: "BTC-AGENTE-V2-" + idTrigger.Hex(), TagStatus: cmm.GenericStatusPendingFinancialAgent.Tag, RecordOwnerData: models.RecordOwnerData{IDUser: agent}}
		foreign := models.TriggersModelType{ID: primitive.NewObjectID(), Tag: "BTC-OTRO-" + idTrigger.Hex(), TagStatus: cmm.GenericStatusPendingFinancialAgent.Tag, RecordOwnerData: models.RecordOwnerData{IDUser: other}}
		testutil.InsertDocuments(t, models.TriggersModel, trigger, corrected, foreign)
		if withRun {
			run := models.AgentRunsModelType{ID: primitive.NewObjectID(), IDTrigger: &trigger.ID, Steps: []models.AgentRunStep{}, Reviews: []models.AgentRunReview{}, RecordOwnerData: models.RecordOwnerData{IDUser: runOwner}}
			testutil.InsertDocuments(t, models.AgentRunsModel, run)
		}
		return trigger, corrected, foreign
	}

	validate := func(t *testing.T, payload fv.JudgeAgentTriggerFormat) (*testutil.NextSpy, cmm.APIResponse) {
		t.Helper()
		if payload.Comment == "" {
			payload.Comment = "Sin edge"
		}
		payload.Steps = []fv.AgentRunStepFormat{{Agent: "FINANCIAL_JUDGE", Attempt: 1}}
		req := httptest.NewRequest(http.MethodPut, "/operation/agent/judge_trigger", nil)
		req = cmm.SetInRequestContext(req, "payload", &payload)
		req = cmm.SetInRequestContext(req, "authSession", &models.SessionsModelType{RecordOwnerData: models.RecordOwnerData{IDUser: agent}})
		rec := httptest.NewRecorder()
		spy := &testutil.NextSpy{}
		dv.JudgeAgentTriggerDataValidate(spy).ServeHTTP(rec, req)
		if spy.Called {
			return spy, cmm.APIResponse{}
		}
		return spy, testutil.DecodeResponse(t, rec)
	}

	t.Run("errores", func(t *testing.T) {
		testutil.RequireMongo(t)
		trigger, corrected, foreign := setup(t, cmm.GenericStatusPendingFinancialAgent, agent, true)
		approved, _, _ := setup(t, cmm.GenericStatusPendingForApprove, agent, true)
		noRun, _, _ := setup(t, cmm.GenericStatusPendingFinancialAgent, agent, false)
		otherRun, _, _ := setup(t, cmm.GenericStatusPendingFinancialAgent, other, true)

		tests := []struct {
			name    string
			payload fv.JudgeAgentTriggerFormat
			want    string
		}{
			{"trigger inexistente", fv.JudgeAgentTriggerFormat{IdTrigger: primitive.NewObjectID().Hex(), Decision: "APPROVED"}, "DVOPR104"},
			{"ya no espera al juez", fv.JudgeAgentTriggerFormat{IdTrigger: approved.ID.Hex(), Decision: "APPROVED"}, "DVOPR105"},
			{"sin corrida", fv.JudgeAgentTriggerFormat{IdTrigger: noRun.ID.Hex(), Decision: "APPROVED"}, "DVOPR106"},
			{"corrida de otro usuario", fv.JudgeAgentTriggerFormat{IdTrigger: otherRun.ID.Hex(), Decision: "APPROVED"}, "DVOPR107"},
			{"cambios sin trigger nuevo", fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "CHANGES_REQUESTED"}, "DVOPR108"},
			{"aprobado con trigger nuevo", fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "APPROVED", IdNewTrigger: corrected.ID.Hex()}, "DVOPR109"},
			{"aprobado con condiciones", fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "APPROVED", Conditions: []string{primitive.NewObjectID().Hex()}}, "DVOPR109"},
			{"trigger nuevo de otro usuario", fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "CHANGES_REQUESTED", IdNewTrigger: foreign.ID.Hex()}, "DVOPR110"},
			{"trigger nuevo igual al juzgado", fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "CHANGES_REQUESTED", IdNewTrigger: trigger.ID.Hex()}, "DVOPR110"},
		}
		for _, tt := range tests {
			spy, res := validate(t, tt.payload)
			if spy.Called || res.Tracking != tt.want {
				t.Errorf("%s: next llamado = %v, tracking = %s; se esperaba %s", tt.name, spy.Called, res.Tracking, tt.want)
			}
		}
	})

	t.Run("validos", func(t *testing.T) {
		testutil.RequireMongo(t)
		trigger, corrected, _ := setup(t, cmm.GenericStatusPendingFinancialAgent, agent, true)
		idCondition := primitive.NewObjectID()

		spy, res := validate(t, fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "APPROVED"})
		if !spy.Called {
			t.Fatalf("aprobado no paso: %+v", res)
		}
		judgement, err := cmm.GetFromRequestContext[*services.AgentTriggerJudgement](spy.Request, "judgement")
		testutil.RequireEmptyError(t, err)
		if judgement.Review != nil || judgement.IDNewTrigger != nil || len(judgement.Steps) != 1 {
			t.Errorf("aprobado = %+v, sin revision ni trigger nuevo", judgement)
		}

		spy, res = validate(t, fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "CHANGES_REQUESTED", Comment: "stop muy ajustado", IdNewTrigger: corrected.ID.Hex(), Conditions: []string{idCondition.Hex()}})
		if !spy.Called {
			t.Fatalf("cambios pedidos no paso: %+v", res)
		}
		judgement, err = cmm.GetFromRequestContext[*services.AgentTriggerJudgement](spy.Request, "judgement")
		testutil.RequireEmptyError(t, err)
		if judgement.IDNewTrigger == nil || *judgement.IDNewTrigger != corrected.ID || len(judgement.IDConditions) != 1 || judgement.IDConditions[0] != idCondition {
			t.Errorf("cambios pedidos = %+v", judgement)
		}
		if judgement.Review == nil || judgement.Review.Decision != "REJECT" || !strings.Contains(judgement.Review.Comment, "Financial Judge (CHANGES_REQUESTED): stop muy ajustado") {
			t.Errorf("revision = %+v", judgement.Review)
		}

		// Una correccion fallida puede llevar condiciones con REJECTED
		spy, res = validate(t, fv.JudgeAgentTriggerFormat{IdTrigger: trigger.ID.Hex(), Decision: "REJECTED", Conditions: []string{idCondition.Hex()}})
		if !spy.Called {
			t.Errorf("rechazado con condiciones no paso: %+v", res)
		}
	})
}

// requestOf corrida a demanda del flujo y status enviados, creada hace una hora
func requestOf(flow cmm.CatalogStatus, status cmm.CatalogStatus) models.AgentRunRequestsModelType {
	return models.AgentRunRequestsModelType{
		ID: primitive.NewObjectID(), IDFlow: flow.ID, TagFlow: flow.Tag, IDStatus: status.ID, TagStatus: status.Tag,
		CreatedDate: time.Now().UTC().Add(-time.Hour),
	}
}

// insertPendingInstructions inserta n instrucciones pendientes
func insertPendingInstructions(t *testing.T, n int) {
	t.Helper()
	for range n {
		testutil.InsertDocuments(t, models.AgentInstructionsModel, models.AgentInstructionsModelType{
			ID: primitive.NewObjectID(), Instruction: "Revisar el oro", TagStatus: cmm.AgentInstructionStatusPending.Tag, CreatedDate: time.Now().UTC(),
		})
	}
}

// serveValidate ejecuta el data validate con el payload en el contexto. Si no llama a next devuelve la respuesta
func serveValidate(t *testing.T, validate func(http.Handler) http.Handler, payload any) (*testutil.NextSpy, cmm.APIResponse) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req = cmm.SetInRequestContext(req, "payload", payload)
	rec := httptest.NewRecorder()
	spy := &testutil.NextSpy{}
	validate(spy).ServeHTTP(rec, req)
	if spy.Called {
		return spy, cmm.APIResponse{}
	}
	return spy, testutil.DecodeResponse(t, rec)
}

func TestCreateAgentRunRequestDataValidate_Mongo(t *testing.T) {
	tests := []struct {
		name         string
		payload      fv.CreateAgentRunRequestFormat
		setup        func(t *testing.T)
		wantTracking string
	}{
		{name: "empresa con instruccion", payload: fv.CreateAgentRunRequestFormat{TagFlow: cmm.AgentRequestFlowCompany.Tag, Instruction: "Revisar el oro"}},
		{name: "agentes con otro flujo abierto", payload: fv.CreateAgentRunRequestFormat{TagFlow: cmm.AgentRequestFlowAgents.Tag}, setup: func(t *testing.T) {
			testutil.InsertDocuments(t, models.AgentRunRequestsModel, requestOf(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusRunning))
		}},
		{name: "instruccion en el flujo de los agentes", payload: fv.CreateAgentRunRequestFormat{TagFlow: cmm.AgentRequestFlowAgents.Tag, Instruction: "Revisar el oro"}, wantTracking: "DVOPR116"},
		{name: "flujo ya pendiente", payload: fv.CreateAgentRunRequestFormat{TagFlow: cmm.AgentRequestFlowCompany.Tag}, wantTracking: "DVOPR117", setup: func(t *testing.T) {
			testutil.InsertDocuments(t, models.AgentRunRequestsModel, requestOf(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusPending))
		}},
		{name: "cupo diario completo", payload: fv.CreateAgentRunRequestFormat{TagFlow: cmm.AgentRequestFlowAgents.Tag}, wantTracking: "DVOPR118", setup: func(t *testing.T) {
			for range cmm.AgentRunRequestsPerDay {
				testutil.InsertDocuments(t, models.AgentRunRequestsModel, requestOf(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusDone))
			}
		}},
		{name: "tope de instrucciones pendientes", payload: fv.CreateAgentRunRequestFormat{TagFlow: cmm.AgentRequestFlowCompany.Tag, Instruction: "Revisar el oro"}, wantTracking: "DVOPR119", setup: func(t *testing.T) {
			insertPendingInstructions(t, cmm.AgentInstructionsMaxPending)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			if tt.setup != nil {
				tt.setup(t)
			}

			payload := tt.payload
			spy, res := serveValidate(t, dv.CreateAgentRunRequestDataValidate, &payload)
			if tt.wantTracking != "" {
				if spy.Called || res.Tracking != tt.wantTracking {
					t.Fatalf("next llamado = %v, tracking = %s; se esperaba %s", spy.Called, res.Tracking, tt.wantTracking)
				}
				return
			}
			if !spy.Called {
				t.Fatalf("no paso: %+v", res)
			}
			flow, err := cmm.GetFromRequestContext[*cmm.CatalogStatus](spy.Request, "flow")
			testutil.RequireEmptyError(t, err)
			if flow.Tag != payload.TagFlow || flow.ID.IsZero() {
				t.Errorf("flow = %+v, se esperaba %s", flow, payload.TagFlow)
			}
		})
	}
}

func TestCreateAgentInstructionDataValidate_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	insertPendingInstructions(t, cmm.AgentInstructionsMaxPending-1)

	payload := fv.CreateAgentInstructionFormat{Instruction: "Revisar el oro"}
	if spy, res := serveValidate(t, dv.CreateAgentInstructionDataValidate, &payload); !spy.Called {
		t.Fatalf("no paso con %d pendientes: %+v", cmm.AgentInstructionsMaxPending-1, res)
	}

	insertPendingInstructions(t, 1)
	if spy, res := serveValidate(t, dv.CreateAgentInstructionDataValidate, &payload); spy.Called || res.Tracking != "DVOPR111" {
		t.Fatalf("next llamado = %v, tracking = %s; se esperaba DVOPR111", spy.Called, res.Tracking)
	}
}

func TestAgentRunRequestStatusDataValidates_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	pending := requestOf(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusPending)
	running := requestOf(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusRunning)
	testutil.InsertDocuments(t, models.AgentRunRequestsModel, pending, running)
	missing := primitive.NewObjectID().Hex()

	tests := []struct {
		name         string
		validate     func(http.Handler) http.Handler
		payload      any
		wantID       primitive.ObjectID
		wantTracking string
	}{
		{name: "cancelar pendiente", validate: dv.DeleteAgentRunRequestDataValidate, payload: &fv.DeleteAgentRunRequestFormat{IdRequest: pending.ID.Hex()}, wantID: pending.ID},
		{name: "cancelar en ejecucion", validate: dv.DeleteAgentRunRequestDataValidate, payload: &fv.DeleteAgentRunRequestFormat{IdRequest: running.ID.Hex()}, wantTracking: "DVOPR121"},
		{name: "cancelar inexistente", validate: dv.DeleteAgentRunRequestDataValidate, payload: &fv.DeleteAgentRunRequestFormat{IdRequest: missing}, wantTracking: "DVOPR124"},
		{name: "cerrar en ejecucion", validate: dv.FinishAgentRunRequestDataValidate, payload: &fv.FinishAgentRunRequestFormat{IdRequest: running.ID.Hex()}, wantID: running.ID},
		{name: "cerrar pendiente", validate: dv.FinishAgentRunRequestDataValidate, payload: &fv.FinishAgentRunRequestFormat{IdRequest: pending.ID.Hex()}, wantTracking: "DVOPR123"},
		{name: "cerrar inexistente", validate: dv.FinishAgentRunRequestDataValidate, payload: &fv.FinishAgentRunRequestFormat{IdRequest: missing}, wantTracking: "DVOPR124"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spy, res := serveValidate(t, tt.validate, tt.payload)
			if tt.wantTracking != "" {
				if spy.Called || res.Tracking != tt.wantTracking {
					t.Fatalf("next llamado = %v, tracking = %s; se esperaba %s", spy.Called, res.Tracking, tt.wantTracking)
				}
				return
			}
			if !spy.Called {
				t.Fatalf("no paso: %+v", res)
			}
			request, err := cmm.GetFromRequestContext[*models.AgentRunRequestsModelType](spy.Request, "runRequest")
			testutil.RequireEmptyError(t, err)
			if request.ID != tt.wantID {
				t.Errorf("runRequest = %s, se esperaba %s", request.ID.Hex(), tt.wantID.Hex())
			}
		})
	}
}
