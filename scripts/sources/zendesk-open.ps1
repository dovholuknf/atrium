# Open support tickets, as atrium intake items. See docs/runtime/intake-design.md, "Engineering and support are not the
# same shape".
#
# A support case names a customer and a symptom, not a repo. So an item from here has no suggested_cwd, and cannot be
# started until a human says where the work happens.
#
# A support case also carries somebody else's data, and atrium's database is not encrypted. So the item holds the
# identifier and the URL, and the subject line is not copied. The agent reads the ticket through its own tools.
#
# The prompt is a question, because the first job on a support case is working out what the work is.

[CmdletBinding()]
param(
    [string] $ZendeskHost = $env:ZENDESK_HOST,
    [int]    $Limit = 25
)

$ErrorActionPreference = 'Stop'

if (-not $ZendeskHost) {
    # A source that cannot work says so on stderr and exits non-zero. Atrium
    # puts the reason on the row and switches it off after three tries.
    Write-Error 'ZENDESK_HOST is not set, so there is no instance to ask.'
    exit 1
}

# There is no `zd` CLI, so this reads ids from wherever you already have them. Replace this block with whatever your
# instance gives you: a saved view export, a curl through a credential helper, or a call to mcp-gateway on loopback. It
# holds the credential, and atrium holds this path.
$ticketIds = @()
if ($env:ATRIUM_ZENDESK_IDS) {
    $ticketIds = $env:ATRIUM_ZENDESK_IDS -split '[,\s]+' | Where-Object { $_ }
}
if (-not $ticketIds) { return }

$items = foreach ($id in ($ticketIds | Select-Object -First $Limit)) {
    [pscustomobject]@{
        source      = 'zendesk'
        external_id = "$id"
        url         = "https://$ZendeskHost/agent/tickets/$id"
        # The identifier, not the subject. See the header.
        title       = "zendesk-$id"
        why         = 'support case, unread'
        # The shared tag links this triage card to whatever engineering cards come out of it.
        tags        = @('zendesk', 'support', "zendesk-$id")
        # No suggested_cwd. Nothing in the ticket says which repo.
        prompt      = "Read zendesk ticket $id at https://$ZendeskHost/agent/tickets/$id . " +
                      "Summarize it, list any attachments and tell me whether there are any, " +
                      "then tell me which repository you think this is about and why. " +
                      "Do not draft a reply to the customer yet."
    }
}

@($items) | ConvertTo-Json -Depth 5 -AsArray
