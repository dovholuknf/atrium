# Says which job object a process the live scripts start through WMI lands in, and whether the live rooms and pty hosts
# share it. It starts one hidden pwsh through Win32_Process Create with Start-Wmi's flags, that child writes its own
# job's limit flags and member list to a file and exits, and this prints it beside each live atrium process's parents
# and job. It stops, starts or signals nothing else.
#
#   pwsh -NoProfile -ExecutionPolicy Bypass -File probe-start-job.ps1
param([string]$Out)

$ErrorActionPreference = 'Continue'
if ($Out) { Set-Content -LiteralPath $Out -Value "child pid $PID started" }
if (-not ('AtriumProbe.Job' -as [type])) {
  Add-Type -Namespace AtriumProbe -Name Job -MemberDefinition @'
[DllImport("kernel32.dll")] public static extern bool IsProcessInJob(System.IntPtr p, System.IntPtr j, out bool r);
[DllImport("kernel32.dll", SetLastError = true)] public static extern System.IntPtr OpenProcess(uint a, bool i, int pid);
[DllImport("kernel32.dll")] public static extern bool CloseHandle(System.IntPtr h);
[DllImport("kernel32.dll", SetLastError = true)]
public static extern bool QueryInformationJobObject(System.IntPtr j, int cls, System.IntPtr info, int len, out int ret);
'@
}

function Get-InJob([int]$ProcId) {
  $h = [AtriumProbe.Job]::OpenProcess(0x1000, $false, $ProcId)
  if ($h -eq [IntPtr]::Zero) { return 'unreadable' }
  try { $in = $false; [void][AtriumProbe.Job]::IsProcessInJob($h, [IntPtr]::Zero, [ref]$in); "$in" }
  finally { [void][AtriumProbe.Job]::CloseHandle($h) }
}

function Get-Parents([int]$ProcId) {
  $chain = @()
  $p = Get-Process -Id $ProcId -ErrorAction SilentlyContinue
  for ($i = 0; $i -lt 8 -and $p; $i++) {
    $chain += "$($p.Id) $($p.ProcessName)"
    try { $p = $p.Parent } catch { $chain += 'unreadable'; break }
  }
  $chain -join " <- "
}

# The child's part: its own job, read with a null job handle, which asks about the job this process is in.
if ($Out) {
  $buf = [Runtime.InteropServices.Marshal]::AllocHGlobal(1 -shl 16)
  $ret = 0
  $lines = @("child in a job: $(Get-InJob $PID)", "child parents: $(Get-Parents $PID)")
  if ([AtriumProbe.Job]::QueryInformationJobObject([IntPtr]::Zero, 9, $buf, 144, [ref]$ret)) {
    $f = [uint32][Runtime.InteropServices.Marshal]::ReadInt32($buf, 16)
    $lines += ('LimitFlags=0x{0:x} BREAKAWAY_OK={1} SILENT_BREAKAWAY_OK={2} KILL_ON_JOB_CLOSE={3} ACTIVE_PROCESS={4} PROCESS_MEMORY={5} JOB_MEMORY={6}' -f
      $f, [bool]($f -band 0x800), [bool]($f -band 0x1000), [bool]($f -band 0x2000), [bool]($f -band 0x8),
      [bool]($f -band 0x100), [bool]($f -band 0x200))
    $lines += "ProcessMemoryLimit=$([Runtime.InteropServices.Marshal]::ReadInt64($buf, 112)) JobMemoryLimit=$([Runtime.InteropServices.Marshal]::ReadInt64($buf, 120))"
  } else { $lines += "no limit information, Win32 error $([Runtime.InteropServices.Marshal]::GetLastWin32Error())" }
  if ([AtriumProbe.Job]::QueryInformationJobObject([IntPtr]::Zero, 3, $buf, 1 -shl 16, [ref]$ret)) {
    $listed = [Runtime.InteropServices.Marshal]::ReadInt32($buf, 4)
    $lines += "job members: $([Runtime.InteropServices.Marshal]::ReadInt32($buf, 0)) assigned, $listed listed"
    for ($i = 0; $i -lt $listed; $i++) {
      $m = [int][Runtime.InteropServices.Marshal]::ReadIntPtr($buf, 8 + $i * [IntPtr]::Size)
      $c = Get-Process -Id $m -ErrorAction SilentlyContinue
      $lines += "  member $m $($c.ProcessName) $($c.CommandLine)"
    }
  } else { $lines += "no member list, Win32 error $([Runtime.InteropServices.Marshal]::GetLastWin32Error())" }
  Add-Content -LiteralPath $Out -Value ($lines + 'child done')
  exit 0
}

"this shell: pid $PID, in a job: $(Get-InJob $PID), parents: $(Get-Parents $PID)"
$file = Join-Path ([IO.Path]::GetDirectoryName($PSCommandPath)) "probe-start-job-$PID.txt"
$pwsh = (Get-Process -Id $PID).Path
$line = "`"$pwsh`" -NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`" -Out `"$file`""
# Start-Wmi's flags first, CREATE_BREAKAWAY_FROM_JOB | CREATE_NEW_PROCESS_GROUP, then none, as it does.
foreach ($flags in 0x01000200, 0) {
  $prop = @{ ShowWindow = [uint16]0 }
  if ($flags) { $prop.CreateFlags = [uint32]$flags }
  $si = New-CimInstance -ClassName Win32_ProcessStartup -ClientOnly -Property $prop
  $r = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = $line; ProcessStartupInformation = $si }
  ('WMI Create with CreateFlags 0x{0:x} returned {1}, pid {2}' -f $flags, $r.ReturnValue, $r.ProcessId)
  if ($r.ReturnValue -eq 0) { "the child from the parent's side: in a job: $(Get-InJob $r.ProcessId), parents: $(Get-Parents $r.ProcessId)"; break }
}
$sw = [Diagnostics.Stopwatch]::StartNew()
while (-not ((Test-Path -LiteralPath $file) -and (Get-Content -LiteralPath $file) -contains 'child done') -and $sw.Elapsed.TotalSeconds -lt 120) { Start-Sleep -Milliseconds 500 }
if (Test-Path -LiteralPath $file) { Get-Content -LiteralPath $file; Remove-Item -LiteralPath $file }
else { "the child wrote nothing in 120s. still running: $([bool](Get-Process -Id $r.ProcessId -ErrorAction SilentlyContinue))" }
if ($r.ProcessId) { Stop-Process -Id $r.ProcessId -ErrorAction SilentlyContinue }

'live atrium rooms, hubs and pty hosts:'
Get-Process atrium* -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -like 'atrium-pty*' -or $_.CommandLine -match ' "?(room|run|ptyhost)"?( |$)' } |
  ForEach-Object { "  $($_.Id) in a job: $(Get-InJob $_.Id)  $($_.CommandLine)"; "    parents: $(Get-Parents $_.Id)" }
'WMI provider hosts:'
Get-Process WmiPrvSE -ErrorAction SilentlyContinue | ForEach-Object { "  $($_.Id) in a job: $(Get-InJob $_.Id)" }
