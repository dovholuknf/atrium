# Deploy the new binary to both hub and room in one detached pass. This is deploy-batch.ps1 under the name the notes
# use.
#
# It must run detached (Start-Process), because stopping the room ends its supervised terminals. -WhatIf and -NoLagLog
# pass through.
param([switch]$NoLagLog, [switch]$WhatIf)

& "$PSScriptRoot\deploy-batch.ps1" -NoLagLog:$NoLagLog -WhatIf:$WhatIf
exit $LASTEXITCODE
