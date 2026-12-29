package controllers

import (
	"c_trd/backtest"
	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/providers"
	"c_trd/services"
	"net/http"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Listado de oportunidades
func ListOportunitiesController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Creamos el response
		res := cmm.NewResponseHandler(w)

		// Extraemos el payload
		// payload, ok := r.Context().Value("payload").(*fv.TriggerHookFormat)
		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")

		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE001", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE009", nil, err)
			return
		}

		// Sin sesion (usuario sin registro) se usa el id cero y solo se listan las oportunidades publicas
		idUser := primitive.NilObjectID
		if authSession != nil {
			idUser = authSession.IDUser
		}

		opportunities, page, err := services.GetOpportunitiesService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, idUser)
		// Verificamos si hay error de parseo
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Response Data
		data := map[string]any{
			"opportunities": opportunities,
			"page":          page,
		}

		res.Send(http.StatusAccepted, "SUCCESS", "Listado de oportunidades.", "CLIS001", data)
	}
}

// ListApisController lista paginadas las APIs activas con sus parametros y su formato de respuesta para crear condiciones
func ListApisController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE003", nil, err)
			return
		}

		apis, total, err := services.GetActiveApisService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Misma estructura que el listado de oportunidades: "page" es el total de documentos para el paginador
		data := map[string]any{
			"apis": apis,
			"page": total,
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de APIs.", "CLIS002", data)
	}
}

// ListCallbacksController lista los callbacks compatibles con el formato de respuesta de la API seleccionada
func ListCallbacksController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ListCallbacksFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE002", nil, err)
			return
		}

		callbacks := providers.ListCallbacksByResponseFormat(payload.ResponseFormat)
		res.Send(http.StatusOK, "SUCCESS", "Listado de callbacks.", "CLIS003", map[string]any{"callbacks": callbacks})
	}
}

// ListAssetsController lista paginados los assets para los selectores del frontend
func ListAssetsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE004", nil, err)
			return
		}

		assets, total, err := services.GetAssetsService(payload.Limit, payload.Page, payload.Search)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// "page" es el total de documentos para el paginador, igual que los demas listados
		data := map[string]any{
			"assets": assets,
			"page":   total,
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de assets.", "CLIS004", data)
	}
}

// ListCatalogsController lista los catalogos de un type_catalog (ej: acciones o temporalidades de vela)
func ListCatalogsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ListCatalogsFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE005", nil, err)
			return
		}

		catalogs, err := services.GetCatalogsByTypeService(payload.TypeCatalog)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de catalogos.", "CLIS005", map[string]any{"catalogs": catalogs})
	}
}

// ListConditionsController lista paginadas las condiciones para asignarlas a un trigger
func ListConditionsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE006", nil, err)
			return
		}

		// Status permitidos segun el privilegio y el filtro, los arma ListConditionsDataValidate
		idStatuses, err := cmm.GetFromRequestContext[[]primitive.ObjectID](r, "idStatuses")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE014", nil, err)
			return
		}

		// nil si el usuario no inicio sesion
		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE028", nil, err)
			return
		}

		// El id del webhook solo lo ve el dueño de la condicion o el super usuario, la consulta lo omite para el resto
		var idUser primitive.ObjectID
		isSuperUser := false
		if authSession != nil {
			idUser = authSession.IDUser
			isSuperUser = authSession.TagTypePrivilege == cmm.UserPrivilegeSuperUser.Tag
		}

		conditions, total, err := services.GetConditionsService(payload.Limit, payload.Page, payload.Search, idStatuses, idUser, isSuperUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{
			"conditions": conditions,
			"page":       total,
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de condiciones.", "CLIS006", data)
	}
}

// ListTriggersController lista paginados los triggers con su asset, accion, condiciones y temporalidad. Los inactivos
// y reemplazados solo se listan con showReferences
func ListTriggersController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE007", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListTriggersFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE008", nil, err)
			return
		}

		// Sin idReferenceRoot se listan todos los triggers (ObjectID cero)
		var idReferenceRoot primitive.ObjectID
		if filters.IdReferenceRoot != "" {
			idReferenceRoot, err = cmm.ParseHexToObjectId(filters.IdReferenceRoot)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}

		triggers, total, err := services.GetTriggersService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, filters.TagStatus, filters.ShowReferences, idReferenceRoot)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{
			"triggers": triggers,
			"page":     total,
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de triggers.", "CLIS007", data)
	}
}

// ListAgentThesesController lista la cola de tesis de los agentes en orden FIFO
func ListAgentThesesController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE010", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListAgentThesesFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE011", nil, err)
			return
		}

		theses, total, err := services.GetAgentThesesService(payload.Limit, payload.Page, payload.Search, filters.TagStatus, filters.TagTypePrivilege)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de tesis.", "CLIS008", map[string]any{"theses": theses, "page": total})
	}
}

// ListAgentProposalsController lista las propuestas de la empresa de agentes, las mas recientes primero
func ListAgentProposalsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE033", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListAgentProposalsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE034", nil, err)
			return
		}

		proposals, total, err := services.GetAgentProposalsService(payload.Limit, payload.Page, payload.Search, filters.TagType, filters.TagStatus)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de propuestas.", "CLIS019", map[string]any{"proposals": proposals, "page": total})
	}
}

// ListAgentRunsController lista las corridas de los agentes, las mas recientes primero, con los pasos de cada agente
func ListAgentRunsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE012", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListAgentRunsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE013", nil, err)
			return
		}

		var idThesis primitive.ObjectID
		if filters.IdThesis != "" {
			idThesis, err = cmm.ParseHexToObjectId(filters.IdThesis)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}

		runs, total, err := services.GetAgentRunsService(payload.Limit, payload.Page, payload.Search, filters.TagStatus, idThesis)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de corridas.", "CLIS009", map[string]any{"runs": runs, "page": total})
	}
}

// ListAgentCompanyRunsController lista las corridas de la empresa de agentes (memo, ideas y descartes), las mas recientes
// primero
func ListAgentCompanyRunsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE038", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListAgentCompanyRunsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE039", nil, err)
			return
		}

		companyRuns, total, err := services.GetAgentCompanyRunsService(payload.Limit, payload.Page, payload.Search, filters.TagStatus)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de corridas de la empresa de agentes.", "CLIS023", map[string]any{"companyRuns": companyRuns, "page": total})
	}
}

// ListPortfoliosController lista los portfolios del usuario de la sesion con la posicion de cada asset
func ListPortfoliosController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE015", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE016", nil, err)
			return
		}

		portfolios, total, err := services.GetPortfoliosService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de portfolios.", "CLIS010", map[string]any{"portfolios": portfolios, "page": total})
	}
}

// ListPortfolioTransactionsController lista las transacciones de un portfolio del usuario, las ejecutadas mas
// recientemente primero
func ListPortfolioTransactionsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE017", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListPortfolioTransactionsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE018", nil, err)
			return
		}

		portfolio, err := cmm.GetFromRequestContext[*models.PortfolioModelType](r, "portfolio")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE019", nil, err)
			return
		}

		transactionFilters := services.PortfolioTransactionsFilter{TagTypeTransaction: filters.TagTypeTransaction}
		if filters.IdAsset != "" {
			transactionFilters.IDAsset, err = cmm.ParseHexToObjectId(filters.IdAsset)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}
		if filters.IdOpportunity != "" {
			transactionFilters.IDOpportunity, err = cmm.ParseHexToObjectId(filters.IdOpportunity)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}

		transactions, total, err := services.GetPortfolioTransactionsService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, portfolio.ID, portfolio.IDUser, transactionFilters)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de transacciones.", "CLIS011", map[string]any{"transactions": transactions, "page": total})
	}
}

// ListPortfolioRoiController calcula el ROI del portfolio, de cada asset y de cada oportunidad ligada con los precios
// de mercado actuales. No se guarda: cambia con cada precio
func ListPortfolioRoiController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		portfolio, err := cmm.GetFromRequestContext[*models.PortfolioModelType](r, "portfolio")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE020", nil, err)
			return
		}

		transactions, err := services.GetAllPortfolioTransactionsService(portfolio.ID, portfolio.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Precio de los assets en cartera y de los ligados a oportunidades (una consulta por asset)
		idAssets := make([]primitive.ObjectID, 0, len(portfolio.Assets))
		idOpportunities := make([]primitive.ObjectID, 0)
		for _, asset := range portfolio.Assets {
			if asset.Quantity > 0 {
				idAssets = append(idAssets, asset.IDAsset)
			}
		}
		for _, transaction := range transactions {
			if transaction.IDOpportunity != nil && transaction.IDAsset != nil {
				idAssets = append(idAssets, *transaction.IDAsset)
				idOpportunities = append(idOpportunities, *transaction.IDOpportunity)
			}
		}

		prices := services.GetAssetsMarketPricesService(r.Context(), idAssets)

		opportunities, err := services.GetVisibleOpportunitiesByIDsService(idOpportunities, portfolio.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		roi := services.BuildPortfolioRoiService(*portfolio, transactions, prices, opportunities, time.Now().UTC())

		res.Send(http.StatusOK, "SUCCESS", "ROI del portfolio.", "CLIS012", map[string]any{"roi": roi})
	}
}

// ListBacktestDatasetsController lista los datasets de backtest, opcionalmente de un asset
func ListBacktestDatasetsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE021", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListBacktestDatasetsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE022", nil, err)
			return
		}

		var idAsset primitive.ObjectID
		if filters.IdAsset != "" {
			idAsset, err = cmm.ParseHexToObjectId(filters.IdAsset)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}

		datasets, total, err := services.GetBacktestDatasetsService(payload.Limit, payload.Page, payload.Search, idAsset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de datasets de backtest.", "CLIS013", map[string]any{"datasets": datasets, "page": total})
	}
}

// ListBacktestRunsController lista las corridas de backtest sin sus operaciones
func ListBacktestRunsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE023", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListBacktestRunsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE024", nil, err)
			return
		}

		var idTrigger, idDataset primitive.ObjectID
		if filters.IdTrigger != "" {
			idTrigger, err = cmm.ParseHexToObjectId(filters.IdTrigger)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}
		if filters.IdDataset != "" {
			idDataset, err = cmm.ParseHexToObjectId(filters.IdDataset)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
		}

		runs, total, err := services.GetBacktestRunsService(payload.Limit, payload.Page, payload.Search, filters.TagStatus, idTrigger, idDataset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de corridas de backtest.", "CLIS014", map[string]any{"runs": runs, "page": total})
	}
}

// GetBacktestRunController detalle de una corrida de backtest con sus operaciones
func GetBacktestRunController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		run, err := cmm.GetFromRequestContext[*models.BacktestRunsModelType](r, "backtestRun")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE025", nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Corrida de backtest.", "CLIS015", run)
	}
}

// GetBacktestRunBarsController velas del CSV que uso la corrida (el archivo copiado al encolar), para dibujar sus
// operaciones en el grafico del frontend
func GetBacktestRunBarsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		run, err := cmm.GetFromRequestContext[*models.BacktestRunsModelType](r, "backtestRun")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE040", nil, err)
			return
		}

		content, err := services.ReadBacktestDatasetFileService(run.DatasetSha256)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		bars, err := backtest.ParseChartCSV(content)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Velas de la corrida de backtest.", "CLIS024", map[string]any{"bars": backtest.ChartBars(bars)})
	}
}

// ListUsersController lista los usuarios del sistema para el super usuario, sin los datos de la contraseña ni del login
func ListUsersController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE026", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListUsersFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE027", nil, err)
			return
		}

		users, total, err := services.GetUsersService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, filters.TagPrivilege)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de usuarios.", "CLIS016", map[string]any{"users": users, "page": total})
	}
}

// ListMyNotificationsController lista las notificaciones de tipo FRONTEND del usuario de la sesion (cualquier
// privilegio, incluido el super usuario). search filtra por el mensaje y startDate y endDate por la fecha de creacion
func ListMyNotificationsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE029", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE030", nil, err)
			return
		}

		notifications, total, err := services.GetNotificationsService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, authSession.IDUser, cmm.NotificationTypeFrontend.Tag, primitive.NilObjectID)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de notificaciones del usuario.", "CLIS017", map[string]any{"notifications": notifications, "page": total})
	}
}

// ListNotificationsController lista todas las notificaciones (super usuario) con los filtros resueltos en
// ListNotificationsDataValidate. search filtra por el mensaje y startDate y endDate por la fecha de creacion
func ListNotificationsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE031", nil, err)
			return
		}

		notificationsFilter, err := cmm.GetFromRequestContext[*models.NotificationsFilterData](r, "notificationsFilter")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE032", nil, err)
			return
		}

		notifications, total, err := services.GetNotificationsService(payload.Limit, payload.Page, payload.Search, payload.StartDate, payload.EndDate, notificationsFilter.IDUser, notificationsFilter.TagTypeNotification, notificationsFilter.IDStatus)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de notificaciones.", "CLIS018", map[string]any{"notifications": notifications, "page": total})
	}
}

// ListAgentSignalsController estado reciente de cada condicion que evalua el cron (ultimo valor, hace 7 y 30 dias,
// rango, racha y % cumplido) en los ultimos days dias. Lo lee el snapshot de la empresa de agentes
func ListAgentSignalsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.AgentSnapshotFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE035", nil, err)
			return
		}

		now := time.Now().UTC()
		since := now.AddDate(0, 0, -payload.Days)

		conditions, err := services.GetAgentSignalConditionsService()
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idConditions := make([]primitive.ObjectID, 0, len(conditions))
		for idCondition := range conditions {
			idConditions = append(idConditions, idCondition)
		}

		days, err := services.GetAgentSignalDaysService(idConditions, since)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		signals := models.NewAgentSignalSummaries(conditions, days, now)
		res.Send(http.StatusOK, "SUCCESS", "Señales de las condiciones.", "CLIS020", map[string]any{"signals": signals, "since": since})
	}
}

// ListAgentPerformanceController rendimiento de cada trigger, sumando todas sus versiones: oportunidades cerradas en
// los ultimos days dias y su ultimo backtest exitoso. Lo lee el snapshot de la empresa de agentes
func ListAgentPerformanceController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.AgentSnapshotFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE036", nil, err)
			return
		}

		since := time.Now().UTC().AddDate(0, 0, -payload.Days)

		outcomes, err := services.GetAgentOpportunityOutcomesService(since)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		backtests, err := services.GetAgentLatestBacktestsService()
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Versiones de los triggers para sumar el rendimiento de los que se editaron
		idTriggers := make([]primitive.ObjectID, 0, len(outcomes)+len(backtests))
		for _, outcome := range outcomes {
			idTriggers = append(idTriggers, outcome.IDTrigger)
		}
		for _, backtest := range backtests {
			idTriggers = append(idTriggers, backtest.IDTrigger)
		}

		versions, err := services.GetAgentTriggerVersionsService(idTriggers)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		performance := models.NewAgentTriggerPerformances(outcomes, backtests, versions)
		res.Send(http.StatusOK, "SUCCESS", "Rendimiento de los triggers.", "CLIS021", map[string]any{"performance": performance, "since": since})
	}
}

// ListAgentHistoryController tesis, corridas (con las revisiones) y propuestas de los ultimos days dias, las instrucciones
// pendientes del super usuario, mas las que
// siguen pendientes. Lo lee el snapshot de la empresa de agentes para no repetir lo que ya se rechazo
func ListAgentHistoryController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.AgentSnapshotFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE037", nil, err)
			return
		}

		since := time.Now().UTC().AddDate(0, 0, -payload.Days)

		theses, err := services.GetAgentHistoryThesesService(since)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		runs, err := services.GetAgentHistoryRunsService(since)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		proposals, err := services.GetAgentHistoryProposalsService(since)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		instructions, err := services.GetPendingAgentInstructionsService()
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		history := models.NewAgentHistory(theses, runs, proposals)
		history.Instructions = models.NewAgentHistoryInstructions(instructions)
		res.Send(http.StatusOK, "SUCCESS", "Historial de la empresa de agentes.", "CLIS022", map[string]any{"history": history, "since": since})
	}
}

// ListAgentJudgeQueueController triggers que esperan al Financial Judge (los mas antiguos primero, hasta
// cmm.AgentJudgeQueueLimit) con la corrida de los agentes que apunta a cada uno y su ultimo backtest con las operaciones
func ListAgentJudgeQueueController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		triggers, err := services.GetPendingFinancialAgentTriggersService(cmm.AgentJudgeQueueLimit)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		items := make([]models.AgentJudgeQueueItem, 0, len(triggers))
		for _, trigger := range triggers {
			run, err := services.GetAgentRunByTriggerService(trigger.ID)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			backtest, err := services.GetLatestBacktestRunByTriggerService(trigger.ID)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			item := models.AgentJudgeQueueItem{Trigger: trigger}
			if !run.ID.IsZero() {
				item.Run = &run
			}
			if !backtest.ID.IsZero() {
				item.Backtest = &backtest
			}
			items = append(items, item)
		}

		res.Send(http.StatusOK, "SUCCESS", "Triggers que esperan al agente financiero.", "CLIS025", map[string]any{"items": items})
	}
}

// ListAgentInstructionsController lista las instrucciones del super usuario para la empresa de agentes, las mas
// recientes primero
func ListAgentInstructionsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE041", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListAgentInstructionsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE042", nil, err)
			return
		}

		instructions, total, err := services.GetAgentInstructionsService(payload.Limit, payload.Page, payload.Search, filters.TagStatus)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de instrucciones.", "CLIS026", map[string]any{"instructions": instructions, "page": total})
	}
}

// ListAgentRunRequestsController lista las corridas a demanda, las mas recientes primero
func ListAgentRunRequestsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*cmm.PaginationFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE043", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListAgentRunRequestsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "CLISE044", nil, err)
			return
		}

		requests, total, err := services.GetAgentRunRequestsService(payload.Limit, payload.Page, filters.TagStatus, filters.TagFlow)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Listado de corridas a demanda.", "CLIS027", map[string]any{"requests": requests, "page": total})
	}
}
