package data_validates

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/services"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Mensaje del login cuando falla el usuario o la contraseña, es el mismo en ambos casos para no revelar que usuarios existen
const invalidCredentialsMessage = "Usuario o contraseña inválidos"

// Hash con formato valido que se verifica cuando el usuario no existe, asi el login tarda lo mismo exista o no
var dummyPasswordHash = fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", cmm.PasswordHashIterations, strings.Repeat("A", 22), strings.Repeat("A", 43))

// validateUserIsUnique valida que el username y el email (si viene) no los use otro usuario distinto de idUser (al
// crear idUser es primitive.NilObjectID). El middleware responde el error retornado
func validateUserIsUnique(idUser primitive.ObjectID, username string, email *string) *cmm.ErrorHandler {
	existing, err := services.GetUserByUsernameService(username)
	if !err.IsEmtpy() {
		return err
	}
	if !existing.ID.IsZero() && existing.ID != idUser {
		return cmm.NewErrorHandler(fmt.Errorf("username %s", username), fmt.Sprintf("Ya existe un usuario con el username enviado: %s", username), cmm.LevelError, "DVAUT004")
	}

	if email == nil {
		return cmm.NewEmptyErrorHandler()
	}

	existing, err = services.GetUserByEmailService(*email)
	if !err.IsEmtpy() {
		return err
	}
	if !existing.ID.IsZero() && existing.ID != idUser {
		return cmm.NewErrorHandler(fmt.Errorf("email %s", *email), fmt.Sprintf("Ya existe un usuario con el email enviado: %s", *email), cmm.LevelError, "DVAUT005")
	}

	return cmm.NewEmptyErrorHandler()
}

// AuthDataValidate busca la sesion no vencida del token que dejo cmm.AuthenticateRequestMiddleware. La sesion trae la
// copia del usuario y su privilegio, asi se autentica con una sola consulta. Deja la sesion en el contexto (authSession)
func AuthDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		token, err := cmm.GetFromRequestContext[string](r, "sessionToken")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT020", nil, err)
			return
		}

		session, err := services.GetActiveSessionService(services.HashSessionTokenService(token), time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if session.ID.IsZero() {
			res.Send(http.StatusUnauthorized, "FAIL", "La sesion no existe o expiro, inicie sesion nuevamente", "DVAUT002", nil)
			return
		}
		// Sesiones abiertas antes de guardar el usuario en la sesion
		if session.IDUser.IsZero() || session.TagTypePrivilege == "" {
			res.Send(http.StatusUnauthorized, "FAIL", "La sesion no es valida, inicie sesion nuevamente", "DVAUT021", nil)
			return
		}

		r = cmm.SetInRequestContext(r, "authSession", &session)
		next.ServeHTTP(w, r)
	})
}

// OptionalAuthDataValidate para rutas abiertas a usuarios sin registro, va despues de
// cmm.OptionalAuthenticateRequestMiddleware. Sin token la peticion sigue como anonima y authSession queda nil en el
// contexto; con token la sesion debe existir y no estar vencida para que el cliente sepa que debe iniciar sesion de nuevo
func OptionalAuthDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		token, err := cmm.GetFromRequestContext[string](r, "sessionToken")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT023", nil, err)
			return
		}

		// Usuario sin registro
		if token == "" {
			var anonymous *models.SessionsModelType
			r = cmm.SetInRequestContext(r, "authSession", anonymous)
			next.ServeHTTP(w, r)
			return
		}

		session, err := services.GetActiveSessionService(services.HashSessionTokenService(token), time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if session.ID.IsZero() {
			res.Send(http.StatusUnauthorized, "FAIL", "La sesion no existe o expiro, inicie sesion nuevamente", "DVAUT024", nil)
			return
		}
		// Sesiones abiertas antes de guardar el usuario en la sesion
		if session.IDUser.IsZero() || session.TagTypePrivilege == "" {
			res.Send(http.StatusUnauthorized, "FAIL", "La sesion no es valida, inicie sesion nuevamente", "DVAUT025", nil)
			return
		}

		r = cmm.SetInRequestContext(r, "authSession", &session)
		next.ServeHTTP(w, r)
	})
}

// PrivilegesDataValidate deja pasar solo peticiones cuyo usuario de la sesion tenga un privilegio (tag del catalogo
// USER_PRIVILEGES) de allowedTags, ej: PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag). Va despues de AuthDataValidate
func PrivilegesDataValidate(allowedTags ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			res := cmm.NewResponseHandler(w)

			authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, "DVAUT022", nil, err)
				return
			}

			if !models.SessionHasPrivilege(*authSession, allowedTags) {
				res.Send(http.StatusForbidden, "FAIL", "No tiene permisos para esta operacion", "DVAUT006", nil)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// LoginDataValidate valida las credenciales. Si la contraseña es incorrecta suma un intento fallido y al llegar al
// maximo el usuario queda bloqueado un tiempo. Deja el usuario en el contexto (user)
func LoginDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)
		now := time.Now().UTC()

		payload, err := cmm.GetFromRequestContext[*fv.LoginFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT007", nil, err)
			return
		}

		user, err := services.GetUserByUsernameService(strings.ToLower(strings.TrimSpace(payload.Username)))
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		if user.ID.IsZero() {
			// Se verifica un hash de relleno para que la respuesta tarde lo mismo que con un usuario existente
			_, _ = services.VerifyPasswordService(payload.Password, dummyPasswordHash)
			res.Send(http.StatusUnauthorized, "FAIL", invalidCredentialsMessage, "DVAUT008", nil)
			return
		}

		if models.UserIsLocked(user, now) {
			res.Send(http.StatusUnauthorized, "FAIL", "Usuario bloqueado temporalmente por intentos fallidos, intente mas tarde", "DVAUT009", nil)
			return
		}

		match, err := services.VerifyPasswordService(payload.Password, user.PasswordHash)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		if !match {
			err = services.RegisterFailedLoginService(user.ID, now)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			res.Send(http.StatusUnauthorized, "FAIL", invalidCredentialsMessage, "DVAUT010", nil)
			return
		}

		if !user.IsActive {
			res.Send(http.StatusUnauthorized, "FAIL", invalidCredentialsMessage, "DVAUT011", nil)
			return
		}

		r = cmm.SetInRequestContext(r, "user", &user)
		next.ServeHTTP(w, r)
	})
}

// CreateUserDataValidate valida que el privilegio exista y no sea el de super usuario (solo hay uno y se crea desde la
// base de datos) y que el username y el email no esten en uso. Deja el privilegio en el contexto (privilege)
func CreateUserDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateUserFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT012", nil, err)
			return
		}

		privilege, err := findCatalog(payload.IdTypePrivilege, cmm.CatalogTypeUserPrivileges)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if privilege.ID.IsZero() {
			res.Error("FAIL", "El privilegio enviado no existe", "DVAUT013", payload.IdTypePrivilege, cmm.NewEmptyErrorHandler())
			return
		}
		if privilege.ID == cmm.UserPrivilegeSuperUser.ID {
			res.Error("FAIL", "Solo puede existir un super usuario", "DVAUT014", payload.IdTypePrivilege, cmm.NewEmptyErrorHandler())
			return
		}

		err = validateUserIsUnique(primitive.NilObjectID, payload.Username, payload.Email)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "privilege", &privilege)
		next.ServeHTTP(w, r)
	})
}

// UpdatePasswordDataValidate valida la contraseña actual del usuario de la sesion. Deja el usuario en el contexto (authUser)
func UpdatePasswordDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdatePasswordFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT015", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT016", nil, err)
			return
		}

		// El hash de la contraseña no esta en la sesion
		authUser, err := services.GetUserService(authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if authUser.ID.IsZero() || !authUser.IsActive {
			res.Send(http.StatusUnauthorized, "FAIL", "Usuario no disponible", "DVAUT003", nil)
			return
		}

		match, err := services.VerifyPasswordService(payload.CurrentPassword, authUser.PasswordHash)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if !match {
			res.Error("FAIL", "La contraseña actual es incorrecta", "DVAUT017", nil, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "authUser", &authUser)
		next.ServeHTTP(w, r)
	})
}

// ResetUserPasswordDataValidate valida que el usuario exista. Deja el usuario en el contexto (targetUser)
func ResetUserPasswordDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ResetUserPasswordFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT018", nil, err)
			return
		}

		idUser, err := cmm.ParseHexToObjectId(payload.IdUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		user, err := services.GetUserService(idUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if user.ID.IsZero() {
			res.Error("FAIL", "El usuario enviado no existe", "DVAUT019", payload.IdUser, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "targetUser", &user)
		next.ServeHTTP(w, r)
	})
}

// validateApisExist valida que las APIs enviadas existan y no esten borradas. Retorna sus ids en el mismo orden
func validateApisExist(idApisHex []string) ([]primitive.ObjectID, *cmm.ErrorHandler) {
	ids := make([]primitive.ObjectID, 0, len(idApisHex))
	for _, idHex := range idApisHex {
		id, err := cmm.ParseHexToObjectId(idHex)
		if !err.IsEmtpy() {
			return []primitive.ObjectID{}, err
		}
		ids = append(ids, id)
	}

	if len(ids) == 0 {
		return ids, cmm.NewEmptyErrorHandler()
	}

	found, err := services.GetApisByIDsService(ids)
	if !err.IsEmtpy() {
		return []primitive.ObjectID{}, err
	}

	foundIDs := make(map[primitive.ObjectID]bool, len(found))
	for _, api := range found {
		foundIDs[api.ID] = true
	}

	for _, id := range ids {
		if !foundIDs[id] {
			return []primitive.ObjectID{}, cmm.NewErrorHandler(fmt.Errorf("id_api %s", id.Hex()), fmt.Sprintf("La API enviada no existe: %s", id.Hex()), cmm.LevelError, "DVAUT026")
		}
	}

	return ids, cmm.NewEmptyErrorHandler()
}

// UpdateMyUserDataValidate valida que el usuario de la sesion siga activo y que el email no lo use otro usuario.
// Deja el usuario en el contexto (authUser)
func UpdateMyUserDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdateMyUserFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT027", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT028", nil, err)
			return
		}

		authUser, err := services.GetUserService(authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if authUser.ID.IsZero() || !authUser.IsActive {
			res.Send(http.StatusUnauthorized, "FAIL", "Usuario no disponible", "DVAUT029", nil)
			return
		}

		err = validateUserIsUnique(authUser.ID, authUser.Username, payload.Email)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "authUser", &authUser)
		next.ServeHTTP(w, r)
	})
}

// UpdateUserDataValidate valida que el usuario exista, que el privilegio exista y que el username, el email y las
// APIs sean validos. Solo existe un super usuario: no se puede asignar ese privilegio a otro usuario y el super usuario
// no puede quitarse el privilegio ni desactivarse. Deja en el contexto el usuario (targetUser) y los datos de acceso
// ya validados (userAccess)
func UpdateUserDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdateUserFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVAUT030", nil, err)
			return
		}

		idUser, err := cmm.ParseHexToObjectId(payload.IdUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		targetUser, err := services.GetUserService(idUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if targetUser.ID.IsZero() {
			res.Error("FAIL", "El usuario enviado no existe", "DVAUT031", payload.IdUser, cmm.NewEmptyErrorHandler())
			return
		}

		privilege, err := findCatalog(payload.IdTypePrivilege, cmm.CatalogTypeUserPrivileges)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if privilege.ID.IsZero() {
			res.Error("FAIL", "El privilegio enviado no existe", "DVAUT032", payload.IdTypePrivilege, cmm.NewEmptyErrorHandler())
			return
		}

		isSuperUser := targetUser.IDTypePrivilege == cmm.UserPrivilegeSuperUser.ID
		if !isSuperUser && privilege.ID == cmm.UserPrivilegeSuperUser.ID {
			res.Error("FAIL", "Solo puede existir un super usuario", "DVAUT033", payload.IdTypePrivilege, cmm.NewEmptyErrorHandler())
			return
		}
		if isSuperUser && privilege.ID != cmm.UserPrivilegeSuperUser.ID {
			res.Error("FAIL", "El super usuario no puede cambiar su privilegio", "DVAUT034", payload.IdTypePrivilege, cmm.NewEmptyErrorHandler())
			return
		}
		if isSuperUser && !*payload.IsActive {
			res.Error("FAIL", "El super usuario no puede desactivarse", "DVAUT035", nil, cmm.NewEmptyErrorHandler())
			return
		}

		err = validateUserIsUnique(targetUser.ID, payload.Username, payload.Email)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		availableApis, err := validateApisExist(payload.AvailableApis)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		userAccess := models.UserAccessData{
			Username:              payload.Username,
			Privilege:             privilege,
			IsActive:              *payload.IsActive,
			MaxTriggersQuantity:   payload.MaxTriggersQuantity,
			MaxConditionsQuantity: payload.MaxConditionsQuantity,
			AvailableApis:         availableApis,
		}

		r = cmm.SetInRequestContext(r, "targetUser", &targetUser)
		r = cmm.SetInRequestContext(r, "userAccess", &userAccess)
		next.ServeHTTP(w, r)
	})
}
