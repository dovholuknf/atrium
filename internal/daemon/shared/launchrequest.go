package shared

import "github.com/dovholuknf/atrium/internal/base/launchreq"

// LaunchRequest is what the board sends to start a runner. It lives in base/launchreq so lower layers can name it.
type LaunchRequest = launchreq.LaunchRequest
