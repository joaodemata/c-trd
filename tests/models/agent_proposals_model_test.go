package models_test

import (
	"testing"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNewAgentProposalModel(t *testing.T) {
	t.Parallel()

	idCondition := primitive.NewObjectID()
	proposal, err := models.NewAgentProposalModel(
		cmm.AgentProposalTypeConditionRetire,
		"FINANCIAL_ANALYST", "Retirar RSI diario de ETH", "Expiro sin activarse en las ultimas 8 oportunidades",
		nil, nil,
		&idCondition,
		agentOwner,
	)
	testutil.RequireEmptyError(t, err)

	if proposal.ID.IsZero() || proposal.LogicalDelete {
		t.Errorf("propuesta = %+v, debe tener ID y no estar borrada", proposal)
	}
	if proposal.IDType != cmm.AgentProposalTypeConditionRetire.ID || proposal.TagType != cmm.AgentProposalTypeConditionRetire.Tag {
		t.Errorf("tipo = %s, se esperaba %s", proposal.TagType, cmm.AgentProposalTypeConditionRetire.Tag)
	}
	if proposal.TagStatus != cmm.AgentProposalStatusPending.Tag {
		t.Errorf("status = %s, toda propuesta nace pendiente", proposal.TagStatus)
	}
	// payload y evidence se guardan vacios, la spec y la revision como null
	if proposal.Payload == nil || proposal.Evidence == nil || proposal.Spec != nil || proposal.ReviewComment != nil || proposal.ReviewedAt != nil {
		t.Errorf("propuesta = %+v, listas vacias y opcionales nulos", proposal)
	}
	if proposal.IDCondition == nil || *proposal.IDCondition != idCondition {
		t.Errorf("condicion = %v, se esperaba %s", proposal.IDCondition, idCondition.Hex())
	}
	if proposal.IDUser != agentOwner.IDUser {
		t.Errorf("dueño = %s, se esperaba el usuario agente", proposal.IDUser.Hex())
	}
}

func TestIsConditionProposal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		tagType string
		want    bool
	}{
		{cmm.AgentProposalTypeConditionAdjust.Tag, true},
		{cmm.AgentProposalTypeConditionRetire.Tag, true},
		{cmm.AgentProposalTypeAsset.Tag, false},
		{cmm.AgentProposalTypeCallback.Tag, false},
		{cmm.AgentProposalTypeFeature.Tag, false},
	}

	for _, tt := range tests {
		if got := models.IsConditionProposal(tt.tagType); got != tt.want {
			t.Errorf("IsConditionProposal(%s) = %v, se esperaba %v", tt.tagType, got, tt.want)
		}
	}
}

// Cada tipo del catalogo se encuentra por su tag, que es lo que envia el agente
func TestAgentProposalTypesByTag(t *testing.T) {
	t.Parallel()

	for tag, proposalType := range cmm.AgentProposalTypes {
		if proposalType.Tag != tag || proposalType.ID.IsZero() {
			t.Errorf("tipo %s = %+v", tag, proposalType)
		}
	}
	if len(cmm.AgentProposalTypes) != 5 {
		t.Errorf("tipos = %d, se esperaban 5", len(cmm.AgentProposalTypes))
	}
}
