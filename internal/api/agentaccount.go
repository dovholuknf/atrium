package api

// SettingAgentAccount is "1" when the room runs as an account kept only for agents, so the account is the boundary
// and allow-everything is the suggested permission. Empty means the room runs as the person's own account.
const SettingAgentAccount = "agent_account"
