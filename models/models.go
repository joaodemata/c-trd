package models

import (
	cmm "c_trd/common"
)

// RegistryList contains the memory maps for this entire package
var RegistryList = []cmm.ModelRegistry{
	{Name: "triggers", Ptr: &TriggersModel},
	{Name: "catalogs", Ptr: &CatalogsModel},
	{Name: "assets", Ptr: &AssetsModel},
	{Name: "opportunities", Ptr: &OpportunitiesModel},
	{Name: "providers", Ptr: &ProvidersModel},
	{Name: "conditions", Ptr: &ConditionsModel},
	{Name: "apis", Ptr: &ApisModel},
	{Name: "users", Ptr: &UsersModel},
	{Name: "sessions", Ptr: &SessionsModel},
	{Name: "agent_theses", Ptr: &AgentThesesModel},
	{Name: "agent_runs", Ptr: &AgentRunsModel},
	{Name: "agent_proposals", Ptr: &AgentProposalsModel},
	{Name: "agent_company_runs", Ptr: &AgentCompanyRunsModel},
	{Name: "agent_instructions", Ptr: &AgentInstructionsModel},
	{Name: "agent_run_requests", Ptr: &AgentRunRequestsModel},
	{Name: "portfolios", Ptr: &PortfolioModel},
	{Name: "portfolio_transactions", Ptr: &PortfolioTransactionsModel},
	{Name: "condition_evaluations", Ptr: &ConditionEvaluationsModel},
	{Name: "backtest_datasets", Ptr: &BacktestDatasetsModel},
	{Name: "backtest_runs", Ptr: &BacktestRunsModel},
	{Name: "notifications", Ptr: &NotificationsModel},
}
