package models_test

import (
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNewAgentCompanyRunModel(t *testing.T) {
	t.Parallel()

	owner := models.RecordOwnerData{IDUser: primitive.NewObjectID()}
	startedAt := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	run, err := models.NewAgentCompanyRunModel(cmm.AgentRunStatusFailed, models.AgentCompanyRunData{StartedAt: startedAt}, owner)
	testutil.RequireEmptyError(t, err)

	if run.ID.IsZero() || run.IDStatus != cmm.AgentRunStatusFailed.ID || run.TagStatus != cmm.AgentRunStatusFailed.Tag || run.IDUser != owner.IDUser {
		t.Errorf("corrida = %+v", run)
	}
	if !run.StartedAt.Equal(startedAt) || run.FinishedAt.Before(run.StartedAt) {
		t.Errorf("inicio = %s, fin = %s", run.StartedAt, run.FinishedAt)
	}
	// Las listas sin datos se guardan como [] y no como null
	if run.Ideas == nil || run.Discarded == nil || run.IDTheses == nil || run.IDProposals == nil || run.Errors == nil || run.Steps == nil {
		t.Errorf("alguna lista quedo en nil: %+v", run)
	}
}
