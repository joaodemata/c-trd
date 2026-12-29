package services_test

import (
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/services"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// linkedTx transaccion ligada a una oportunidad (usa portfolioTx de operation_service_test.go)
func linkedTx(transaction models.PortfolioTransactionsModelType, idOpportunity primitive.ObjectID) models.PortfolioTransactionsModelType {
	transaction.IDOpportunity = &idOpportunity
	return transaction
}

// cashTx deposito o retiro, sin asset
func cashTx(status cmm.CatalogStatus, day int, value float64) models.PortfolioTransactionsModelType {
	executedAt := time.Date(2026, 10, day, 12, 0, 0, 0, time.UTC)
	return models.PortfolioTransactionsModelType{ID: primitive.NewObjectID(), TagTypeTransaction: status.Tag, Value: value, ExecutedAt: executedAt, CreatedDate: executedAt}
}

// requirePointer compara un monto opcional: want nil exige nil
func requirePointer(t *testing.T, field string, got *float64, want *float64) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Errorf("%s = %v, se esperaba null", field, *got)
		}
		return
	}
	if got == nil {
		t.Errorf("%s = null, se esperaba %v", field, *want)
		return
	}
	requireAmount(t, field, *got, *want)
}

func amount(value float64) *float64 { return &value }

func TestBuildPortfolioRoiService(t *testing.T) {
	t.Parallel()

	btc, eth := primitive.NewObjectID(), primitive.NewObjectID()
	idOpportunity := primitive.NewObjectID()
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

	// Compra 2 BTC a 100 y vende 1 a 150 (comision 1) ligadas a la oportunidad; compra ETH sin oportunidad
	transactions := []models.PortfolioTransactionsModelType{
		cashTx(cmm.TransactionTypeDeposit, 1, 1000),
		linkedTx(portfolioTx(btc, cmm.TransactionTypeBuy, 2, 2, 200, 0), idOpportunity),
		linkedTx(portfolioTx(btc, cmm.TransactionTypeSell, 3, 1, 150, 1), idOpportunity),
		portfolioTx(eth, cmm.TransactionTypeBuy, 4, 2, 400, 0),
	}
	portfolio := models.PortfolioModelType{
		ID: primitive.NewObjectID(),
		Assets: []models.PortfolioAsset{
			{IDAsset: btc, TagAsset: "ASSET-BTC", Quantity: 1, AverageCost: 100, CostBasis: 100, RealizedPnL: 49},
			{IDAsset: eth, TagAsset: "ASSET-ETH", Quantity: 2, AverageCost: 200, CostBasis: 400},
		},
	}
	// ETH no tiene precio: se valora a su costo
	prices := map[primitive.ObjectID]float64{btc: 300}
	opportunities := map[primitive.ObjectID]models.OpportunitiesModelType{
		idOpportunity: {ID: idOpportunity, TagTrigger: "TRIGGER-RSI", TagAction: "ACTION-BUY", TagStatus: cmm.OpportunityStatusFinished.Tag,
			PriceActiveOportunity: amount(100), PriceAchieved: amount(160)},
	}

	roi := services.BuildPortfolioRoiService(portfolio, transactions, prices, opportunities, now)

	if !roi.Partial || len(roi.Warnings) != 1 {
		t.Errorf("partial = %v, warnings = %v; falta el precio de ETH", roi.Partial, roi.Warnings)
	}
	if roi.IDPortfolio != portfolio.ID || !roi.CalculatedAt.Equal(now) {
		t.Errorf("portfolio = %s, calculado = %v", roi.IDPortfolio.Hex(), roi.CalculatedAt)
	}

	// Assets
	if len(roi.Assets) != 2 {
		t.Fatalf("assets = %d, se esperaban 2", len(roi.Assets))
	}
	requirePointer(t, "BTC marketPrice", roi.Assets[0].MarketPrice, amount(300))
	requirePointer(t, "BTC marketValue", roi.Assets[0].MarketValue, amount(300))
	requirePointer(t, "BTC unrealizedPnl", roi.Assets[0].UnrealizedPnL, amount(200))
	requirePointer(t, "ETH marketPrice", roi.Assets[1].MarketPrice, nil)
	requirePointer(t, "ETH unrealizedPnl", roi.Assets[1].UnrealizedPnL, nil)

	// Totales
	requireAmount(t, "investedCost", roi.Totals.InvestedCost, 600)
	requireAmount(t, "costBasis", roi.Totals.CostBasis, 500)
	requireAmount(t, "marketValue", roi.Totals.MarketValue, 700)
	requireAmount(t, "realizedPnl", roi.Totals.RealizedPnL, 49)
	requireAmount(t, "unrealizedPnl", roi.Totals.UnrealizedPnL, 200)
	requirePointer(t, "roiOnInvested", roi.Totals.RoiOnInvested, amount(249.0/600))
	requireAmount(t, "netDeposits", roi.Totals.NetDeposits, 1000)
	requireAmount(t, "cash", roi.Totals.Cash, 549)
	requireAmount(t, "equity", roi.Totals.Equity, 1249)
	requirePointer(t, "roiOnEquity", roi.Totals.RoiOnEquity, amount(0.249))

	// Oportunidad: su propio costo promedio, no el del portfolio
	if len(roi.Opportunities) != 1 {
		t.Fatalf("oportunidades = %d, se esperaba 1", len(roi.Opportunities))
	}
	opportunity := roi.Opportunities[0]
	if opportunity.TagTrigger != "TRIGGER-RSI" || opportunity.IDAsset != btc || opportunity.Transactions != 2 || opportunity.Warning != "" {
		t.Errorf("oportunidad = %+v", opportunity)
	}
	requireAmount(t, "quantityBought", opportunity.QuantityBought, 2)
	requireAmount(t, "quantitySold", opportunity.QuantitySold, 1)
	requireAmount(t, "openQuantity", opportunity.OpenQuantity, 1)
	requireAmount(t, "investedCost", opportunity.InvestedCost, 200)
	requireAmount(t, "proceeds", opportunity.Proceeds, 149)
	requireAmount(t, "averageCost", opportunity.AverageCost, 100)
	requireAmount(t, "realizedPnl", opportunity.RealizedPnL, 49)
	requirePointer(t, "unrealizedPnl", opportunity.UnrealizedPnL, amount(200))
	requirePointer(t, "roi", opportunity.Roi, amount(249.0/200))
	requirePointer(t, "plannedPriceChange", opportunity.PlannedPriceChange, amount(0.6))
}

func TestBuildPortfolioRoiService_RoiOnEquity(t *testing.T) {
	t.Parallel()

	btc := primitive.NewObjectID()
	portfolio := models.PortfolioModelType{Assets: []models.PortfolioAsset{{IDAsset: btc, Quantity: 2, AverageCost: 100, CostBasis: 200}}}
	prices := map[primitive.ObjectID]float64{btc: 150}

	tests := []struct {
		name         string
		transactions []models.PortfolioTransactionsModelType
		want         *float64
	}{
		{"sin depositos", []models.PortfolioTransactionsModelType{
			portfolioTx(btc, cmm.TransactionTypeBuy, 1, 2, 200, 0),
		}, nil},
		{"compras mayores a los depositos", []models.PortfolioTransactionsModelType{
			cashTx(cmm.TransactionTypeDeposit, 1, 100),
			portfolioTx(btc, cmm.TransactionTypeBuy, 2, 2, 200, 0),
		}, nil},
		{"retiro descuenta de los depositos", []models.PortfolioTransactionsModelType{
			cashTx(cmm.TransactionTypeDeposit, 1, 500),
			portfolioTx(btc, cmm.TransactionTypeBuy, 2, 2, 200, 0),
			cashTx(cmm.TransactionTypeWithdrawal, 3, 100),
		}, amount(100.0 / 400)}, // equity = cash 200 + mercado 300 = 500 sobre depositos netos 400
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			roi := services.BuildPortfolioRoiService(portfolio, tt.transactions, prices, nil, time.Now().UTC())

			requirePointer(t, "roiOnEquity", roi.Totals.RoiOnEquity, tt.want)
			requirePointer(t, "roiOnInvested", roi.Totals.RoiOnInvested, amount(0.5))
			if tt.want == nil && len(roi.Warnings) != 1 {
				t.Errorf("warnings = %v, se esperaba el motivo por el que no se calcula", roi.Warnings)
			}
		})
	}
}

func TestBuildPortfolioRoiService_OpportunityWithoutRoi(t *testing.T) {
	t.Parallel()

	btc := primitive.NewObjectID()
	idOpportunity := primitive.NewObjectID()

	tests := []struct {
		name         string
		transactions []models.PortfolioTransactionsModelType
		prices       map[primitive.ObjectID]float64
	}{
		{"ventas mayores a sus compras", []models.PortfolioTransactionsModelType{
			portfolioTx(btc, cmm.TransactionTypeBuy, 1, 2, 200, 0),
			linkedTx(portfolioTx(btc, cmm.TransactionTypeSell, 2, 1, 150, 0), idOpportunity),
		}, map[primitive.ObjectID]float64{btc: 300}},
		{"cantidad abierta sin precio", []models.PortfolioTransactionsModelType{
			linkedTx(portfolioTx(btc, cmm.TransactionTypeBuy, 1, 2, 200, 0), idOpportunity),
		}, map[primitive.ObjectID]float64{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			roi := services.BuildPortfolioRoiService(models.PortfolioModelType{}, tt.transactions, tt.prices, nil, time.Now().UTC())

			if len(roi.Opportunities) != 1 {
				t.Fatalf("oportunidades = %d, se esperaba 1", len(roi.Opportunities))
			}
			opportunity := roi.Opportunities[0]
			requirePointer(t, "roi", opportunity.Roi, nil)
			if opportunity.Warning == "" {
				t.Error("se esperaba el motivo por el que no se calcula el ROI")
			}
			// La oportunidad ya no es visible: sin sus datos pero con sus transacciones
			if opportunity.TagTrigger != "" || opportunity.PlannedPriceChange != nil {
				t.Errorf("oportunidad no visible = %+v, no debe tener sus datos", opportunity)
			}
		})
	}
}

func TestBuildPortfolioRoiService_EmptyPortfolio(t *testing.T) {
	t.Parallel()

	roi := services.BuildPortfolioRoiService(models.PortfolioModelType{}, nil, nil, nil, time.Now().UTC())

	if roi.Assets == nil || roi.Opportunities == nil || roi.Warnings == nil {
		t.Error("las listas deben ser [] y no null")
	}
	if roi.Partial || roi.Totals.RoiOnInvested != nil || roi.Totals.RoiOnEquity != nil {
		t.Errorf("roi = %+v, un portfolio vacio no tiene ROI", roi.Totals)
	}
}

// Pruebas con MongoDB: usan testutil.RequireMongo, no pueden ser paralelas porque comparten la base

func TestGetCatalogByTagService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	testutil.InsertCatalogs(t, cmm.CatalogTypeVisibility, cmm.VisibilityPrivate, cmm.VisibilityPublic)
	deleted := models.CatalogsModelType{
		ID:            primitive.NewObjectID(),
		TypeCatalog:   cmm.CatalogTypeVisibility,
		Tag:           "VISIBILITY_DELETED",
		Name:          "Borrado",
		LogicalDelete: true,
	}
	testutil.InsertDocuments(t, models.CatalogsModel, deleted)

	tests := []struct {
		name        string
		tag         string
		typeCatalog string
		wantID      primitive.ObjectID
	}{
		{"existe", cmm.VisibilityPublic.Tag, cmm.CatalogTypeVisibility, cmm.VisibilityPublic.ID},
		{"otro type_catalog", cmm.VisibilityPublic.Tag, cmm.CatalogTypeGenericStatus, primitive.NilObjectID},
		{"borrado logico", deleted.Tag, cmm.CatalogTypeVisibility, primitive.NilObjectID},
		{"no existe", "VISIBILITY_NONE", cmm.CatalogTypeVisibility, primitive.NilObjectID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := services.GetCatalogByTagService(tt.tag, tt.typeCatalog)
			testutil.RequireEmptyError(t, err)
			if got.ID != tt.wantID {
				t.Errorf("id = %s, se esperaba %s", got.ID.Hex(), tt.wantID.Hex())
			}
		})
	}
}

// visibleOpportunity oportunidad del dueño con la visibilidad enviada
func visibleOpportunity(idOwner primitive.ObjectID, visibility cmm.CatalogStatus, allowedUsers []primitive.ObjectID, createdDate time.Time) models.OpportunitiesModelType {
	if allowedUsers == nil {
		allowedUsers = []primitive.ObjectID{}
	}
	return models.OpportunitiesModelType{
		ID:                   primitive.NewObjectID(),
		Asset:                "Bitcoin",
		RecordOwnerData:      models.RecordOwnerData{IDUser: idOwner},
		RecordVisibilityData: models.RecordVisibilityData{IDTypeVisibility: visibility.ID, TagTypeVisibility: visibility.Tag, AllowedUsers: allowedUsers},
		CreatedDate:          createdDate,
	}
}

func TestGetOpportunitiesService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	idOwner, idAllowed, idStranger := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()

	public := visibleOpportunity(idOwner, cmm.VisibilityPublic, nil, base.Add(-time.Hour))
	private := visibleOpportunity(idOwner, cmm.VisibilityPrivate, nil, base.Add(-2*time.Hour))
	whitelist := visibleOpportunity(idOwner, cmm.VisibilityWhitelist, []primitive.ObjectID{idAllowed}, base.Add(-3*time.Hour))
	deleted := visibleOpportunity(idOwner, cmm.VisibilityPublic, nil, base)
	deleted.LogicalDelete = true
	ethereum := visibleOpportunity(idOwner, cmm.VisibilityPublic, nil, base.Add(-4*time.Hour))
	ethereum.Asset = "Ethereum"
	testutil.InsertDocuments(t, models.OpportunitiesModel, public, private, whitelist, deleted, ethereum)

	tests := []struct {
		name      string
		idUser    primitive.ObjectID
		search    string
		limit     int
		page      int
		wantIDs   []primitive.ObjectID
		wantTotal int64
	}{
		{"anonimo solo publicas", primitive.NilObjectID, "", 10, 1, []primitive.ObjectID{public.ID, ethereum.ID}, 2},
		{"dueño ve todas las suyas", idOwner, "", 10, 1, []primitive.ObjectID{public.ID, private.ID, whitelist.ID, ethereum.ID}, 4},
		{"en lista blanca", idAllowed, "", 10, 1, []primitive.ObjectID{public.ID, whitelist.ID, ethereum.ID}, 3},
		{"otro usuario solo publicas", idStranger, "", 10, 1, []primitive.ObjectID{public.ID, ethereum.ID}, 2},
		{"busqueda sin mayusculas", idOwner, "ethe", 10, 1, []primitive.ObjectID{ethereum.ID}, 1},
		{"segunda pagina", idOwner, "", 2, 2, []primitive.ObjectID{whitelist.ID, ethereum.ID}, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, total, err := services.GetOpportunitiesService(tt.limit, tt.page, tt.search, time.Time{}, time.Time{}, tt.idUser)
			testutil.RequireEmptyError(t, err)
			if total != tt.wantTotal {
				t.Errorf("total = %d, se esperaba %d", total, tt.wantTotal)
			}
			if len(got) != len(tt.wantIDs) {
				t.Fatalf("oportunidades = %d, se esperaban %d", len(got), len(tt.wantIDs))
			}
			for i, want := range tt.wantIDs {
				if got[i].ID != want {
					t.Errorf("oportunidad %d = %s, se esperaba %s (mas recientes primero)", i, got[i].ID.Hex(), want.Hex())
				}
			}
		})
	}
}

func TestGetConditionsService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	idOwner := primitive.NewObjectID()
	pine := "codigo pine"
	condition := models.ConditionsModelType{
		ID:              primitive.NewObjectID(),
		Tag:             "RSI-BTC",
		IDStatus:        cmm.GenericStatusActive.ID,
		TagStatus:       cmm.GenericStatusActive.Tag,
		IDWebhook:       primitive.NewObjectID(),
		PineCode:        &pine,
		RecordOwnerData: models.RecordOwnerData{IDUser: idOwner},
	}
	inactive := models.ConditionsModelType{ID: primitive.NewObjectID(), Tag: "MACD-ETH", IDStatus: cmm.GenericStatusInactive.ID, TagStatus: cmm.GenericStatusInactive.Tag}
	testutil.InsertDocuments(t, models.ConditionsModel, condition, inactive)

	tests := []struct {
		name        string
		idUser      primitive.ObjectID
		isSuperUser bool
		wantWebhook bool
	}{
		{"super usuario ve el webhook", primitive.NewObjectID(), true, true},
		{"dueño ve el webhook", idOwner, false, true},
		{"otro usuario no", primitive.NewObjectID(), false, false},
		{"anonimo no", primitive.NilObjectID, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statuses := []primitive.ObjectID{cmm.GenericStatusActive.ID}
			got, total, err := services.GetConditionsService(10, 1, "", statuses, tt.idUser, tt.isSuperUser)
			testutil.RequireEmptyError(t, err)
			if total != 1 || len(got) != 1 || got[0].ID != condition.ID {
				t.Fatalf("total = %d y condiciones = %d, se esperaba solo %s (filtro por status)", total, len(got), condition.ID.Hex())
			}

			hasWebhook := !got[0].IDWebhook.IsZero()
			hasPine := got[0].PineCode != nil
			if hasWebhook != tt.wantWebhook || hasPine != tt.wantWebhook {
				t.Errorf("id_webhook = %v y pine_code = %v, se esperaba que vinieran: %v", hasWebhook, hasPine, tt.wantWebhook)
			}
		})
	}
}

func TestGetBacktestDatasetsService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	idAsset := primitive.NewObjectID()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	gaps := []models.BacktestGap{{From: base, To: base.Add(16 * time.Hour), MissingBars: 15}}
	older := models.BacktestDatasetsModelType{ID: primitive.NewObjectID(), IDAsset: idAsset, TagAsset: "AAPL", IDCandlestickTimeframe: primitive.NewObjectID(), Gaps: gaps, LastUpdatedAt: base}
	newer := models.BacktestDatasetsModelType{ID: primitive.NewObjectID(), IDAsset: idAsset, TagAsset: "AAPL", IDCandlestickTimeframe: primitive.NewObjectID(), Gaps: gaps, LastUpdatedAt: base.Add(time.Hour)}
	otherAsset := models.BacktestDatasetsModelType{ID: primitive.NewObjectID(), IDAsset: primitive.NewObjectID(), TagAsset: "BTC", IDCandlestickTimeframe: primitive.NewObjectID(), Gaps: gaps, LastUpdatedAt: base}
	deleted := models.BacktestDatasetsModelType{ID: primitive.NewObjectID(), IDAsset: idAsset, TagAsset: "AAPL", IDCandlestickTimeframe: primitive.NewObjectID(), LastUpdatedAt: base, LogicalDelete: true}
	testutil.InsertDocuments(t, models.BacktestDatasetsModel, older, newer, otherAsset, deleted)

	t.Run("filtra por asset, ordena y no trae los huecos", func(t *testing.T) {
		got, total, err := services.GetBacktestDatasetsService(10, 1, "", idAsset)
		testutil.RequireEmptyError(t, err)
		if total != 2 || len(got) != 2 || got[0].ID != newer.ID || got[1].ID != older.ID {
			t.Fatalf("total = %d, datasets = %d, se esperaban newer y older", total, len(got))
		}
		for _, dataset := range got {
			if dataset.Gaps == nil || len(dataset.Gaps) != 0 {
				t.Errorf("gaps = %v, se esperaba []", dataset.Gaps)
			}
		}
	})

	t.Run("busca por tag y pagina", func(t *testing.T) {
		got, total, err := services.GetBacktestDatasetsService(1, 2, "aap", primitive.NilObjectID)
		testutil.RequireEmptyError(t, err)
		if total != 2 || len(got) != 1 || got[0].ID != older.ID {
			t.Errorf("total = %d, datasets = %d, se esperaba older en la pagina 2", total, len(got))
		}
	})
}

func TestAgentRunRequestCounts_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	now := time.Now().UTC()
	started := now.Add(-time.Minute)
	old := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusDone, now.Add(-cmm.AgentRunRequestsWindow-time.Minute), nil)
	deleted := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusPending, now.Add(-time.Hour), nil)
	deleted.LogicalDelete = true
	testutil.InsertDocuments(t, models.AgentRunRequestsModel,
		old, deleted,
		runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusFailed, now.Add(-2*time.Hour), nil),
		runRequest(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusRunning, now.Add(-time.Hour), &started),
	)

	// Cupo diario: no cuenta la vieja ni la borrada
	since := now.Add(-cmm.AgentRunRequestsWindow)
	total, err := services.CountAgentRunRequestsSinceService(since)
	testutil.RequireEmptyError(t, err)
	if total != 2 {
		t.Errorf("corridas del dia = %d, se esperaban 2", total)
	}

	// Abiertas por flujo: la de los agentes esta en ejecucion; la de la empresa borrada no cuenta
	tests := []struct {
		flow cmm.CatalogStatus
		want int64
	}{
		{cmm.AgentRequestFlowAgents, 1},
		{cmm.AgentRequestFlowCompany, 0},
	}
	for _, tt := range tests {
		open, err := services.CountOpenAgentRunRequestsService(tt.flow.Tag)
		testutil.RequireEmptyError(t, err)
		if open != tt.want {
			t.Errorf("abiertas de %s = %d, se esperaban %d", tt.flow.Tag, open, tt.want)
		}
	}

	requests, page, err := services.GetAgentRunRequestsService(10, 1, "", cmm.AgentRequestFlowCompany.Tag)
	testutil.RequireEmptyError(t, err)
	if page != 2 || len(requests) != 2 || requests[0].CreatedDate.Before(requests[1].CreatedDate) {
		t.Errorf("listado de la empresa = %d de %d, se esperaban 2 con la mas reciente primero", len(requests), page)
	}
}
