package routers

import (
	"net/http"

	cmm "c_trd/common"
	"c_trd/controllers"
	dv "c_trd/data_validates"
	fv "c_trd/format_validates"
)

func operationRoutes(server *http.ServeMux) *http.ServeMux {
	// Router Decorator pointing to server
	api := cmm.NewRouter(server)
	// Routes
	api.Post("/operation/create/oportunity", controllers.CreateOportunityController(), generalRateLimit)
	// Sesion -> privilegio -> format validates (trigger y visibilidad del mismo body) -> data validates
	// El agente tambien crea triggers y condiciones: nacen pendientes de revision del super usuario
	api.Post("/operation/create/trigger", controllers.CreateTriggerController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag, cmm.UserPrivilegeAgent.Tag), fv.CreateTriggerFormatValidate, fv.VisibilityFormatValidate, dv.VisibilityDataValidate, dv.CreateTriggerDataValidate)
	// Reemplaza el trigger: el anterior queda borrado e inactivo y el nuevo apunta a el (id_reference e id_reference_root)
	api.Put("/operation/update/trigger", controllers.UpdateTriggerController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.UpdateTriggerFormatValidate, dv.UpdateTriggerDataValidate)
	api.Post("/operation/create/condition", controllers.CreateConditionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag, cmm.UserPrivilegeAgent.Tag), fv.CreateConditionFormatValidate, fv.VisibilityFormatValidate, dv.VisibilityDataValidate, dv.CreateConditionDataValidate)

	// Revision del super usuario de lo que crean los agentes. Rechazar borra logicamente; aprobar un trigger aprueba sus condiciones
	api.Put("/operation/review/condition", controllers.ReviewConditionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.ReviewConditionFormatValidate, dv.ReviewConditionDataValidate)
	api.Put("/operation/review/trigger", controllers.ReviewTriggerController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.ReviewTriggerFormatValidate, dv.ReviewTriggerDataValidate)
	// Propuestas de la empresa de agentes que no son tesis: las crea el agente y solo el super usuario las revisa
	api.Post("/operation/create/agent_proposal", controllers.CreateAgentProposalController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag), fv.CreateAgentProposalFormatValidate, dv.CreateAgentProposalDataValidate)
	// Resultado de la corrida semanal de la empresa de agentes: guarda el memo del CEO y lo notifica al super usuario
	api.Post("/operation/create/agent_company_run", controllers.CreateAgentCompanyRunController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag), fv.CreateAgentCompanyRunFormatValidate)
	api.Put("/operation/review/agent_proposal", controllers.ReviewAgentProposalController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.ReviewAgentProposalFormatValidate, dv.ReviewAgentProposalDataValidate)

	// Eliminar (STATUS-DEAD, sin borrado logico) y revivir (super usuario). Eliminar una condicion elimina sus triggers y
	// ambos cancelan las oportunidades en curso; revivir la condicion la deja inactiva y el trigger se revive aparte
	api.Put("/operation/delete/condition", controllers.DeleteConditionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.DeleteConditionFormatValidate, dv.DeleteConditionDataValidate)
	api.Put("/operation/revive/condition", controllers.ReviveConditionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.ReviveConditionFormatValidate, dv.ReviveConditionDataValidate)
	api.Put("/operation/delete/trigger", controllers.DeleteTriggerController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.DeleteTriggerFormatValidate, dv.DeleteTriggerDataValidate)
	api.Put("/operation/revive/trigger", controllers.ReviveTriggerController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.ReviveTriggerFormatValidate, dv.ReviveTriggerDataValidate)

	// Cola de tesis de los agentes: el super usuario y la empresa de agentes (usuario agente, con cupo semanal)
	api.Post("/operation/create/agent_thesis", controllers.CreateAgentThesisController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag, cmm.UserPrivilegeAgent.Tag), fv.CreateAgentThesisFormatValidate, dv.CreateAgentThesisDataValidate)
	api.Put("/operation/delete/agent_thesis", controllers.DeleteAgentThesisController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.DeleteAgentThesisFormatValidate, dv.DeleteAgentThesisDataValidate)
	// Corridas del runner de los jueves en la noche (usuario agente): toma hasta 5 tesis FIFO y cierra cada corrida
	api.Post("/operation/agent/start_run", controllers.StartAgentRunController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag))
	api.Put("/operation/agent/finish_run", controllers.FinishAgentRunController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag), fv.FinishAgentRunFormatValidate, dv.FinishAgentRunDataValidate)
	// Instrucciones del super usuario para la empresa de agentes: las lee la siguiente corrida de la empresa
	api.Post("/operation/create/agent_instruction", controllers.CreateAgentInstructionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.CreateAgentInstructionFormatValidate, dv.CreateAgentInstructionDataValidate)
	api.Put("/operation/delete/agent_instruction", controllers.DeleteAgentInstructionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.DeleteAgentInstructionFormatValidate, dv.DeleteAgentInstructionDataValidate)
	// Corridas a demanda: el super usuario las pide (empresa o agentes de las tesis) y el runner del host las toma (-poll)
	api.Post("/operation/create/agent_run_request", controllers.CreateAgentRunRequestController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.CreateAgentRunRequestFormatValidate, dv.CreateAgentRunRequestDataValidate)
	api.Put("/operation/delete/agent_run_request", controllers.DeleteAgentRunRequestController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.DeleteAgentRunRequestFormatValidate, dv.DeleteAgentRunRequestDataValidate)
	api.Post("/operation/agent/claim_run_request", controllers.ClaimAgentRunRequestController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag))
	api.Put("/operation/agent/finish_run_request", controllers.FinishAgentRunRequestController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag), fv.FinishAgentRunRequestFormatValidate, dv.FinishAgentRunRequestDataValidate)
	// Veredicto del Financial Judge sobre un trigger que espera al agente financiero (usuario agente, fase del juez del runner)
	api.Put("/operation/agent/judge_trigger", controllers.JudgeAgentTriggerController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeAgent.Tag), fv.JudgeAgentTriggerFormatValidate, dv.JudgeAgentTriggerDataValidate)

	// CSV de Google Trends por asset: se sube manualmente y las condiciones lo leen desde el mismo servidor
	api.Post("/operation/google_trends/upload", controllers.GoogleTrendsUploadController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.GoogleTrendsUploadFormatValidate, dv.GoogleTrendsUploadDataValidate)
	api.Post("/operation/google_trends/series", controllers.GoogleTrendsSeriesController(), cmm.LocalOnlyMiddleware, fv.GoogleTrendsSeriesFormatValidate, dv.GoogleTrendsSeriesDataValidate)

	// Portfolio del usuario (super usuario o generico): cada uno solo ve y edita los suyos. Borrar el portfolio borra sus transacciones
	api.Post("/operation/create/portfolio", controllers.CreatePortfolioController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(portfolioPrivileges...), fv.CreatePortfolioFormatValidate, dv.CreatePortfolioDataValidate)
	api.Put("/operation/update/portfolio", controllers.UpdatePortfolioController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(portfolioPrivileges...), fv.UpdatePortfolioFormatValidate, dv.UpdatePortfolioDataValidate)
	api.Put("/operation/delete/portfolio", controllers.DeletePortfolioController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(portfolioPrivileges...), fv.DeletePortfolioFormatValidate, dv.DeletePortfolioDataValidate)
	// Transacciones: cada cambio reconstruye la posicion del asset en el portfolio desde su historial
	api.Post("/operation/create/portfolio_transaction", controllers.CreatePortfolioTransactionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(portfolioPrivileges...), fv.CreatePortfolioTransactionFormatValidate, dv.CreatePortfolioTransactionDataValidate)
	api.Put("/operation/update/portfolio_transaction", controllers.UpdatePortfolioTransactionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(portfolioPrivileges...), fv.UpdatePortfolioTransactionFormatValidate, dv.UpdatePortfolioTransactionDataValidate)
	api.Put("/operation/delete/portfolio_transaction", controllers.DeletePortfolioTransactionController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(portfolioPrivileges...), fv.DeletePortfolioTransactionFormatValidate, dv.DeletePortfolioTransactionDataValidate)

	// Backtesting (super usuario): el CSV "Export chart data" de TradingView es uno por asset y temporalidad y trae las
	// señales de varios triggers; la subida tiene tiempos de conexion mas largos. Las corridas quedan en cola y las ejecuta el binario cmd/backtester, nunca el servidor
	api.Post("/operation/backtest/upload_dataset", controllers.BacktestDatasetUploadController(), generalRateLimit, cmm.RequestDeadlineMiddleware(cmm.BacktestUploadReadTimeout, cmm.BacktestUploadWriteTimeout), cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.BacktestDatasetUploadFormatValidate, dv.BacktestDatasetUploadDataValidate)
	api.Post("/operation/backtest/create_runs", controllers.CreateBacktestRunsController(), generalRateLimit, cmm.AuthenticateRequestMiddleware, dv.AuthDataValidate, dv.PrivilegesDataValidate(cmm.UserPrivilegeSuperUser.Tag), fv.CreateBacktestRunsFormatValidate, dv.CreateBacktestRunsDataValidate)

	return server

}
