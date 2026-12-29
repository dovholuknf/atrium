package store

// SettingUsagePaused is the accounts at a usage limit and the cards to resume when it clears, as JSON. The daemon reads
// it from memory, and this is the copy a restart needs. Empty is none.
const SettingUsagePaused = "usage_paused"
