package data_validates

import (
	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/services"
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ListTriggersDataValidate valida que el tagStatus exista en el catalogo de status genericos y que solo se pida un
// status distinto de activo junto con showReferences
func ListTriggersDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		filters, err := cmm.GetFromRequestContext[*fv.ListTriggersFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS001", nil, err)
			return
		}

		// Sin tagStatus no hay nada que validar
		if filters.TagStatus == "" {
			next.ServeHTTP(w, r)
			return
		}

		status, err := services.GetCatalogByTagService(filters.TagStatus, cmm.CatalogTypeGenericStatus)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if status.ID.IsZero() {
			res.Error("FAIL", "El tagStatus enviado no existe", "DVLIS002", filters.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		// Los triggers inactivos y reemplazados solo se listan con showReferences. Los pendientes de aprobacion y los no
		// aprobados si, para revisar lo que crearon los agentes, y los eliminados para poder revivirlos
		reviewable := status.Tag == cmm.GenericStatusPendingForApprove.Tag || status.Tag == cmm.GenericStatusNotApproved.Tag
		listable := status.Tag == cmm.GenericStatusActive.Tag || status.Tag == cmm.GenericStatusDead.Tag || reviewable
		if !listable && !filters.ShowReferences {
			res.Error("FAIL", "Para listar triggers inactivos o reemplazados se debe enviar showReferences=true", "DVLIS003", filters.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		next.ServeHTTP(w, r)
	})
}

// ListConditionsDataValidate arma los status que se pueden listar (idStatuses). Sin sesion o sin privilegio solo se
// listan las condiciones activas o inactivas y el filtro idStatus debe ser uno de esos. El super usuario lista todas y es
// el unico que puede filtrar por tagStatus. El agente tambien ve todas para reutilizar las pendientes y no volver a
// crear las no aprobadas. Va despues de OptionalAuthDataValidate y ListConditionsFormatValidate
func ListConditionsDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS004", nil, err)
			return
		}

		filters, err := cmm.GetFromRequestContext[*fv.ListConditionsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS005", nil, err)
			return
		}

		privilege := ""
		if authSession != nil {
			privilege = authSession.TagTypePrivilege
		}
		isSuperUser := privilege == cmm.UserPrivilegeSuperUser.Tag
		seesAll := isSuperUser || privilege == cmm.UserPrivilegeAgent.Tag

		if filters.TagStatus != "" && !isSuperUser {
			res.Send(http.StatusForbidden, "FAIL", "Solo el super usuario puede filtrar por tagStatus", "DVLIS006", nil)
			return
		}

		// Sin filtro: el super usuario y el agente ven todas, el resto solo las activas o inactivas
		if filters.IdStatus == "" && filters.TagStatus == "" {
			idStatuses := []primitive.ObjectID{}
			if !seesAll {
				idStatuses = []primitive.ObjectID{cmm.GenericStatusActive.ID, cmm.GenericStatusInactive.ID}
			}
			r = cmm.SetInRequestContext(r, "idStatuses", idStatuses)
			next.ServeHTTP(w, r)
			return
		}

		var status models.CatalogsModelType
		if filters.TagStatus != "" {
			status, err = services.GetCatalogByTagService(filters.TagStatus, cmm.CatalogTypeGenericStatus)
		} else {
			status, err = findCatalog(filters.IdStatus, cmm.CatalogTypeGenericStatus)
		}
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if status.ID.IsZero() {
			res.Error("FAIL", "El status enviado no existe", "DVLIS007", nil, cmm.NewEmptyErrorHandler())
			return
		}

		visible := status.ID == cmm.GenericStatusActive.ID || status.ID == cmm.GenericStatusInactive.ID
		if !visible && !seesAll {
			res.Send(http.StatusForbidden, "FAIL", "Solo se pueden listar condiciones activas o inactivas", "DVLIS008", nil)
			return
		}

		r = cmm.SetInRequestContext(r, "idStatuses", []primitive.ObjectID{status.ID})
		next.ServeHTTP(w, r)
	})
}

// ListPortfolioTransactionsDataValidate valida que el portfolio sea del usuario. Deja el portfolio en el contexto
// (portfolio). Va despues de AuthDataValidate y ListPortfolioTransactionsFormatValidate
func ListPortfolioTransactionsDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		filters, err := cmm.GetFromRequestContext[*fv.ListPortfolioTransactionsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS009", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS010", nil, err)
			return
		}

		idPortfolio, err := cmm.ParseHexToObjectId(filters.IdPortfolio)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := services.GetPortfolioService(idPortfolio, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if portfolio.ID.IsZero() {
			res.Error("FAIL", "El portfolio enviado no existe", "DVLIS011", filters.IdPortfolio, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "portfolio", &portfolio)
		next.ServeHTTP(w, r)
	})
}

// PortfolioRoiDataValidate valida que el portfolio sea del usuario. Deja el portfolio en el contexto (portfolio)
func PortfolioRoiDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.PortfolioRoiFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS012", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS013", nil, err)
			return
		}

		idPortfolio, err := cmm.ParseHexToObjectId(payload.IdPortfolio)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := services.GetPortfolioService(idPortfolio, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if portfolio.ID.IsZero() {
			res.Error("FAIL", "El portfolio enviado no existe", "DVLIS014", payload.IdPortfolio, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "portfolio", &portfolio)
		next.ServeHTTP(w, r)
	})
}

// GetBacktestRunDataValidate valida que la corrida de backtest exista. La deja en el contexto (backtestRun)
func GetBacktestRunDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.GetBacktestRunFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS015", nil, err)
			return
		}

		idRun, err := cmm.ParseHexToObjectId(payload.IdRun)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		run, err := services.GetBacktestRunService(idRun)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if run.ID.IsZero() {
			res.Error("FAIL", "La corrida de backtest no existe", "DVLIS016", payload.IdRun, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "backtestRun", &run)
		next.ServeHTTP(w, r)
	})
}

// ListNotificationsDataValidate busca el usuario del filtro username (las notificaciones guardan solo el id_user) y
// los catalogos de tipo y status enviados. Deja en el contexto el filtro ya resuelto (notificationsFilter)
func ListNotificationsDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		filters, err := cmm.GetFromRequestContext[*fv.ListNotificationsFormat](r, "filters")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVLIS017", nil, err)
			return
		}

		notificationsFilter := models.NotificationsFilterData{}

		if filters.Username != "" {
			user, err := services.GetUserByUsernameService(strings.ToLower(strings.TrimSpace(filters.Username)))
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			if user.ID.IsZero() {
				res.Error("FAIL", "El usuario enviado no existe", "DVLIS018", filters.Username, cmm.NewEmptyErrorHandler())
				return
			}
			notificationsFilter.IDUser = user.ID
		}

		if filters.IdTypeNotification != "" {
			typeNotification, err := findCatalog(filters.IdTypeNotification, cmm.CatalogTypeNotification)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			if typeNotification.ID.IsZero() {
				res.Error("FAIL", "El tipo de notificacion enviado no existe", "DVLIS019", filters.IdTypeNotification, cmm.NewEmptyErrorHandler())
				return
			}
			notificationsFilter.TagTypeNotification = typeNotification.Tag
		}

		if filters.IdStatus != "" {
			status, err := findCatalog(filters.IdStatus, cmm.CatalogTypeNotificationStatus)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			if status.ID.IsZero() {
				res.Error("FAIL", "El status de notificacion enviado no existe", "DVLIS020", filters.IdStatus, cmm.NewEmptyErrorHandler())
				return
			}
			notificationsFilter.IDStatus = status.ID
		}

		r = cmm.SetInRequestContext(r, "notificationsFilter", &notificationsFilter)
		next.ServeHTTP(w, r)
	})
}
