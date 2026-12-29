package models_test

import (
	"strings"
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNewBacktestRunModel(t *testing.T) {
	t.Parallel()

	dataset := models.BacktestDatasetsModelType{
		ID: primitive.NewObjectID(), FileSha256: "abc",
		FirstBarAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), LastBarAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	trigger := models.TriggersModelType{
		ID: primitive.NewObjectID(), Tag: "BTC-EMA", Name: "EMA", TagAsset: "BTC", TagAction: cmm.ActionTagBuy,
		TagCandlestickTimeframe: "4-HOURS", MaxCandlestickQty: 30,
	}
	pineSha := "def"
	settings := models.BacktestSettings{FeeBps: 10, SlippageBps: 5, ConditionSource: cmm.BacktestConditionSourceAuto}

	run, err := models.NewBacktestRunModel(dataset, trigger, &pineSha, settings, models.RecordOwnerData{})
	testutil.RequireEmptyError(t, err)

	if run.TagStatus != cmm.BacktestRunStatusQueued.Tag || run.IDStatus != cmm.BacktestRunStatusQueued.ID {
		t.Errorf("status = %s, se esperaba %s", run.TagStatus, cmm.BacktestRunStatusQueued.Tag)
	}
	if run.IDDataset != dataset.ID || run.DatasetSha256 != "abc" || !run.DatasetLastBarAt.Equal(dataset.LastBarAt) {
		t.Errorf("copia del dataset = %s %s %s", run.IDDataset.Hex(), run.DatasetSha256, run.DatasetLastBarAt)
	}
	if run.IDTrigger != trigger.ID || run.TagTrigger != "BTC-EMA" || run.MaxCandlestickQty != 30 || *run.PineCodeSha256 != "def" {
		t.Errorf("copia del trigger = %+v", run)
	}
	if run.Conditions == nil || run.Trades == nil || run.Results != nil || run.StartedAt != nil || run.Error != nil {
		t.Errorf("resultado inicial = conditions %v trades %v results %v", run.Conditions, run.Trades, run.Results)
	}
}

func TestBacktestTriggerProblems(t *testing.T) {
	t.Parallel()

	idAsset := primitive.NewObjectID()
	idTimeframe := primitive.NewObjectID()
	dataset := models.BacktestDatasetsModelType{IDAsset: idAsset, TagAsset: "BTC", IDCandlestickTimeframe: idTimeframe, TagCandlestickTimeframe: "1-DAY"}
	code := "//@version=6\nindicator(\"x\")"
	blank := "   "
	valid := models.TriggersModelType{Tag: "BTC-EMA", IDAsset: idAsset, IDCandlestickTimeframe: idTimeframe, TagAction: cmm.ActionTagBuy, MaxCandlestickQty: 5, PineCode: &code}

	tests := []struct {
		name   string
		change func(*models.TriggersModelType)
		want   string
	}{
		{"valido", func(*models.TriggersModelType) {}, ""},
		{"otro asset", func(tr *models.TriggersModelType) { tr.IDAsset = primitive.NewObjectID(); tr.TagAsset = "ETH" }, "el trigger es de ETH y el dataset de BTC"},
		{"otra temporalidad", func(tr *models.TriggersModelType) {
			tr.IDCandlestickTimeframe = primitive.NewObjectID()
			tr.TagCandlestickTimeframe = "4-HOURS"
		}, "el trigger es de velas 4-HOURS"},
		{"sin pine_code", func(tr *models.TriggersModelType) { tr.PineCode = nil }, "no tiene pine_code"},
		{"pine_code en blanco", func(tr *models.TriggersModelType) { tr.PineCode = &blank }, "no tiene pine_code"},
		{"accion sin sentido", func(tr *models.TriggersModelType) { tr.TagAction = "ACTION-HOLD" }, "no tiene un sentido de compra o venta"},
		{"sin velas", func(tr *models.TriggersModelType) { tr.MaxCandlestickQty = 0 }, "max_candlestick_qty debe ser al menos 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			trigger := valid
			tt.change(&trigger)
			problems := models.BacktestTriggerProblems(trigger, dataset)
			if tt.want == "" {
				if len(problems) != 0 {
					t.Fatalf("problemas = %v, se esperaba ninguno", problems)
				}
				return
			}
			if len(problems) != 1 || !strings.Contains(problems[0], tt.want) {
				t.Errorf("problemas = %v, se esperaba uno con %q", problems, tt.want)
			}
		})
	}
}

func TestAgentBacktestSettings(t *testing.T) {
	t.Parallel()

	settings := models.AgentBacktestSettings()
	if settings.FeeBps != cmm.AgentBacktestFeeBps || settings.SlippageBps != cmm.AgentBacktestSlippageBps || settings.ConditionSource != cmm.BacktestConditionSourceAuto {
		t.Errorf("settings = %+v", settings)
	}
}

func TestNewBacktestDatasetModel(t *testing.T) {
	t.Parallel()

	asset := models.AssetsModelType{ID: primitive.NewObjectID(), Tag: "BTC", Name: "Bitcoin"}
	timeframe := models.CatalogsModelType{ID: primitive.NewObjectID(), Tag: "4-HOURS", Name: "4 horas"}
	file := models.BacktestDatasetFileData{FileSha256: "abc", RowCount: 10}

	dataset, err := models.NewBacktestDatasetModel(asset, timeframe, file, models.RecordOwnerData{})
	testutil.RequireEmptyError(t, err)

	if dataset.IDAsset != asset.ID || dataset.Asset != "Bitcoin" || dataset.TagCandlestickTimeframe != "4-HOURS" || dataset.RowCount != 10 {
		t.Errorf("dataset = %+v", dataset)
	}
	if dataset.Gaps == nil {
		t.Errorf("gaps = nil, se esperaba []")
	}
}
