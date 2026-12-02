package format_validates

import (
	"c_trd/common"
)

// El username solo acepta minusculas y numeros para que no se repita con otra capitalizacion.
// Las contraseñas tienen un maximo para que el hash no se use para saturar el servidor

// LoginFormat credenciales del usuario
type LoginFormat struct {
	Username string `json:"username" validate:"required,max=32"`
	Password string `json:"password" validate:"required,max=128"`
}

var LoginFormatValidate = common.FormatValidateMiddleware[LoginFormat]

// CreateUserFormat datos del usuario que crea el super usuario. idTypePrivilege es un catalogo USER_PRIVILEGES.
// Email, name y lastName son opcionales
type CreateUserFormat struct {
	Username        string  `json:"username" validate:"required,min=3,max=32,alphanum,lowercase"`
	Password        string  `json:"password" validate:"required,min=8,max=128"`
	IdTypePrivilege string  `json:"idTypePrivilege" validate:"required,mongodb"`
	Email           *string `json:"email" validate:"omitempty,email,lowercase,max=254"`
	Name            *string `json:"name" validate:"omitempty,min=1,max=100"`
	LastName        *string `json:"lastName" validate:"omitempty,min=1,max=100"`
}

var CreateUserFormatValidate = common.FormatValidateMiddleware[CreateUserFormat]

// UpdatePasswordFormat cambio de contraseña del super usuario de la sesion, requiere la contraseña actual
type UpdatePasswordFormat struct {
	CurrentPassword string `json:"currentPassword" validate:"required,max=128"`
	NewPassword     string `json:"newPassword" validate:"required,min=8,max=128,nefield=CurrentPassword"`
}

var UpdatePasswordFormatValidate = common.FormatValidateMiddleware[UpdatePasswordFormat]

// ResetUserPasswordFormat el super usuario asigna una contraseña nueva a otro usuario (no hay recuperacion por email)
type ResetUserPasswordFormat struct {
	IdUser      string `json:"idUser" validate:"required,mongodb"`
	NewPassword string `json:"newPassword" validate:"required,min=8,max=128"`
}

var ResetUserPasswordFormatValidate = common.FormatValidateMiddleware[ResetUserPasswordFormat]

// UpdateMyUserFormat datos que el usuario de la sesion actualiza de su cuenta. Reemplazan los guardados: un campo
// en null o que no se envia borra el dato. telegramChatId es el chat_id que entrega el bot (negativo en grupos)
type UpdateMyUserFormat struct {
	Email          *string `json:"email" validate:"omitempty,email,lowercase,max=254"`
	Name           *string `json:"name" validate:"omitempty,min=1,max=100"`
	LastName       *string `json:"lastName" validate:"omitempty,min=1,max=100"`
	TelegramChatId *int64  `json:"telegramChatId" validate:"omitempty,ne=0"`
}

var UpdateMyUserFormatValidate = common.FormatValidateMiddleware[UpdateMyUserFormat]

// UpdateUserFormat el super usuario reemplaza todos los datos de un usuario (la contraseña tiene su propia ruta).
// Los opcionales en null o que no se envian se borran: los maximos quedan sin limite y availableApis en []
type UpdateUserFormat struct {
	IdUser          string  `json:"idUser" validate:"required,mongodb"`
	Username        string  `json:"username" validate:"required,min=3,max=32,alphanum,lowercase"`
	IdTypePrivilege string  `json:"idTypePrivilege" validate:"required,mongodb"`
	IsActive        *bool   `json:"isActive" validate:"required"`
	Email           *string `json:"email" validate:"omitempty,email,lowercase,max=254"`
	Name            *string `json:"name" validate:"omitempty,min=1,max=100"`
	LastName        *string `json:"lastName" validate:"omitempty,min=1,max=100"`
	TelegramChatId  *int64  `json:"telegramChatId" validate:"omitempty,ne=0"`
	// null es sin limite
	MaxTriggersQuantity   *int     `json:"maxTriggersQuantity" validate:"omitempty,min=0"`
	MaxConditionsQuantity *int     `json:"maxConditionsQuantity" validate:"omitempty,min=0"`
	AvailableApis         []string `json:"availableApis" validate:"omitempty,unique,dive,mongodb"`
}

var UpdateUserFormatValidate = common.FormatValidateMiddleware[UpdateUserFormat]
