package models_test

import (
	"testing"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNewAgentRunRequestModel(t *testing.T) {
	t.Parallel()

	idInstruction := primitive.NewObjectID()
	tests := []struct {
		name          string
		flow          cmm.CatalogStatus
		idInstruction *primitive.ObjectID
	}{
		{"empresa con instruccion", cmm.AgentRequestFlowCompany, &idInstruction},
		{"agentes sin instruccion", cmm.AgentRequestFlowAgents, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			request, err := models.NewAgentRunRequestModel(tt.flow, tt.idInstruction, testOwner)
			testutil.RequireEmptyError(t, err)
			if request.ID.IsZero() || request.LogicalDelete || request.CreatedDate.IsZero() {
				t.Errorf("corrida = %+v, debe tener ID y fecha y no estar borrada", request)
			}
			if request.IDFlow != tt.flow.ID || request.TagFlow != tt.flow.Tag || request.Flow != tt.flow.Name {
				t.Errorf("flujo = %s, se esperaba %s", request.TagFlow, tt.flow.Tag)
			}
			if request.IDStatus != cmm.AgentRequestStatusPending.ID || request.TagStatus != cmm.AgentRequestStatusPending.Tag {
				t.Errorf("status = %s, toda corrida a demanda nace pendiente", request.TagStatus)
			}
			if request.IDInstruction != tt.idInstruction {
				t.Errorf("id_instruction = %v, se esperaba %v", request.IDInstruction, tt.idInstruction)
			}
			if request.StartedAt != nil || request.FinishedAt != nil || request.Error != nil {
				t.Errorf("una corrida nueva no tiene inicio, fin ni error: %+v", request)
			}
			if request.IDUser != testOwner.IDUser {
				t.Errorf("dueño = %s, se esperaba %s", request.IDUser.Hex(), testOwner.IDUser.Hex())
			}
		})
	}
}

func TestAgentRequestFlowsByTag(t *testing.T) {
	t.Parallel()

	for _, flow := range []cmm.CatalogStatus{cmm.AgentRequestFlowCompany, cmm.AgentRequestFlowAgents} {
		if got := cmm.AgentRequestFlows[flow.Tag]; got != flow {
			t.Errorf("AgentRequestFlows[%s] = %+v, se esperaba %+v", flow.Tag, got, flow)
		}
	}
	if len(cmm.AgentRequestFlows) != 2 {
		t.Errorf("flujos = %d, se esperaban 2", len(cmm.AgentRequestFlows))
	}
}
