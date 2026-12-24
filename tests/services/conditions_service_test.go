package services_test

import (
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/services"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Pruebas con MongoDB: usan testutil.RequireMongo, no pueden ser paralelas porque comparten la base

func TestLockConditionsService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	locked := mongoCondition(cmm.GenericStatusInactive)
	untouched := mongoCondition(cmm.GenericStatusInactive)
	testutil.InsertDocuments(t, models.ConditionsModel, locked, untouched)

	testutil.RequireEmptyError(t, services.LockConditionsService([]primitive.ObjectID{locked.ID}))
	if !testutil.FindByID[models.ConditionsModelType](t, models.ConditionsModel, locked.ID).IsProcessing {
		t.Errorf("la condicion bloqueada tiene is_processing false")
	}
	if testutil.FindByID[models.ConditionsModelType](t, models.ConditionsModel, untouched.ID).IsProcessing {
		t.Errorf("se bloqueo una condicion que no estaba en la lista")
	}

	testutil.RequireEmptyError(t, services.UnlockConditionsService([]primitive.ObjectID{locked.ID}))
	if testutil.FindByID[models.ConditionsModelType](t, models.ConditionsModel, locked.ID).IsProcessing {
		t.Errorf("la condicion sigue bloqueada despues de liberarla")
	}
}

func TestSaveConditionResultsService_Mongo(t *testing.T) {
	executedAt := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	nextExecutionAt := executedAt.Add(time.Hour)
	active := cmm.GenericStatusActive

	// seed condicion bloqueada en status y oportunidad en curso que la usa inactiva
	seed := func(t *testing.T, status cmm.CatalogStatus) (models.ConditionsModelType, models.OpportunitiesModelType) {
		t.Helper()
		condition := mongoCondition(status)
		condition.IsProcessing = true
		testutil.InsertDocuments(t, models.ConditionsModel, condition)

		opportunity := mongoOpportunity(cmm.OpportunityStatusOngoing, executedAt.Add(24*time.Hour), false)
		opportunity.Conditions = []models.Condition{opportunityCondition(condition.ID, cmm.GenericStatusInactive)}
		testutil.InsertDocuments(t, models.OpportunitiesModel, opportunity)
		return condition, opportunity
	}
	results := func(idCondition primitive.ObjectID, idEvaluation primitive.ObjectID) ([]services.ConditionStatusChange, []services.ConditionExecutionUpdate, []models.ConditionEvaluationsModelType) {
		return []services.ConditionStatusChange{{IDCondition: idCondition, NewStatus: active}},
			[]services.ConditionExecutionUpdate{{IDCondition: idCondition, ExecutedAt: executedAt, NextExecutionAt: nextExecutionAt, NewStatus: &active}},
			[]models.ConditionEvaluationsModelType{{ID: idEvaluation, IDCondition: idCondition, Evaluated: true, Accepted: true, ExecutedAt: executedAt}}
	}
	opportunityConditionTag := func(t *testing.T, id primitive.ObjectID) string {
		t.Helper()
		return testutil.FindByID[models.OpportunitiesModelType](t, models.OpportunitiesModel, id).Conditions[0].TagStatus
	}

	t.Run("guarda status, ejecucion y evaluacion", func(t *testing.T) {
		testutil.RequireMongo(t)
		condition, opportunity := seed(t, cmm.GenericStatusInactive)

		err := services.SaveConditionResultsService(results(condition.ID, primitive.NewObjectID()))
		testutil.RequireEmptyError(t, err)

		got := requireConditionStatus(t, condition.ID, cmm.GenericStatusActive)
		if got.IsProcessing || got.LastExecutedAt == nil || !got.LastExecutedAt.Equal(executedAt) || got.NextExecutionAt == nil || !got.NextExecutionAt.Equal(nextExecutionAt) {
			t.Errorf("is_processing = %v, last_executed_at = %v, next_execution_at = %v; se esperaban false, %v y %v",
				got.IsProcessing, got.LastExecutedAt, got.NextExecutionAt, executedAt, nextExecutionAt)
		}
		if tag := opportunityConditionTag(t, opportunity.ID); tag != active.Tag {
			t.Errorf("condicion de la oportunidad = %s, se esperaba %s", tag, active.Tag)
		}
		if count := testutil.CountDocuments(t, models.ConditionEvaluationsModel, bson.M{"id_condition": condition.ID}); count != 1 {
			t.Errorf("evaluaciones = %d, se esperaba 1", count)
		}
	})

	t.Run("no pisa una condicion eliminada mientras se evaluaba", func(t *testing.T) {
		testutil.RequireMongo(t)
		condition, _ := seed(t, cmm.GenericStatusDead)

		err := services.SaveConditionResultsService(results(condition.ID, primitive.NewObjectID()))
		testutil.RequireEmptyError(t, err)

		// Sigue eliminada y bloqueada: el lock lo libera revivirla
		if got := requireConditionStatus(t, condition.ID, cmm.GenericStatusDead); !got.IsProcessing {
			t.Errorf("is_processing = false, se esperaba que siguiera bloqueada")
		}
	})

	t.Run("si falla la evaluacion hace rollback del lote", func(t *testing.T) {
		testutil.RequireMongo(t)
		condition, opportunity := seed(t, cmm.GenericStatusInactive)
		// Una evaluacion con el mismo _id hace fallar el insert dentro de la transaccion
		idEvaluation := primitive.NewObjectID()
		testutil.InsertDocuments(t, models.ConditionEvaluationsModel, models.ConditionEvaluationsModelType{ID: idEvaluation, IDCondition: primitive.NewObjectID()})

		err := services.SaveConditionResultsService(results(condition.ID, idEvaluation))
		testutil.RequireTrackingCode(t, err, "SCONE007")

		if got := requireConditionStatus(t, condition.ID, cmm.GenericStatusInactive); !got.IsProcessing {
			t.Errorf("se libero el lock, se esperaba rollback")
		}
		if tag := opportunityConditionTag(t, opportunity.ID); tag != cmm.GenericStatusInactive.Tag {
			t.Errorf("condicion de la oportunidad = %s, se esperaba rollback a %s", tag, cmm.GenericStatusInactive.Tag)
		}
	})
}
