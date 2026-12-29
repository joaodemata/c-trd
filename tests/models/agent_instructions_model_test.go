package models_test

import (
	"testing"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"
)

func TestNewAgentInstructionModel(t *testing.T) {
	t.Parallel()

	instruction, err := models.NewAgentInstructionModel("Estudiar el oro como cobertura", testOwner)
	testutil.RequireEmptyError(t, err)
	if instruction.ID.IsZero() || instruction.LogicalDelete || instruction.CreatedDate.IsZero() {
		t.Errorf("instruccion = %+v, debe tener ID y fecha y no estar borrada", instruction)
	}
	if instruction.IDStatus != cmm.AgentInstructionStatusPending.ID || instruction.TagStatus != cmm.AgentInstructionStatusPending.Tag {
		t.Errorf("status = %s, toda instruccion nace pendiente", instruction.TagStatus)
	}
	if instruction.IDCompanyRun != nil || instruction.ConsumedAt != nil {
		t.Error("una instruccion nueva no fue leida por ninguna corrida")
	}
	if instruction.Instruction != "Estudiar el oro como cobertura" || instruction.IDUser != testOwner.IDUser {
		t.Errorf("texto = %q, dueño = %s", instruction.Instruction, instruction.IDUser.Hex())
	}
}
