# Installs, updates and removes the collector for real, with the files from build/ and a hub on this PC. CI runs this on a
# machine that is thrown away afterwards. Do not run it on a PC that already has a collector.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Set-Location (Join-Path $PSScriptRoot '..')

function Want($expected, $got, $what) {
  if ("$got" -ne "$expected") { throw "expected $expected but got $got for $what" }
  Write-Host "ok: $what is $expected"
}
function State { Invoke-RestMethod http://127.0.0.1:8110/api/state }

go build -o build/hub.exe .
$env:DONUTWALL_TOKEN = 'only-for-this-test-1234'
$hub = Start-Process build/hub.exe -ArgumentList 'hub', '-data', 'build/data' -PassThru -NoNewWindow
$files = Start-Process python -ArgumentList '-m', 'http.server', '8111', '--bind', '127.0.0.1', '--directory', 'build' -PassThru -NoNewWindow
$env:DONUTWALL_FROM = 'http://127.0.0.1:8111'
$place = Join-Path $env:LOCALAPPDATA 'DonutWall'
$run = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
try {
  for ($i = 0; $i -lt 30; $i++) { try { State | Out-Null; Invoke-WebRequest "$env:DONUTWALL_FROM/SHA256SUMS" -UseBasicParsing | Out-Null; break } catch { Start-Sleep 1 } }
  $install = [scriptblock]::Create((Get-Content -Raw install/install.ps1))

  Write-Host "`n=== a wrong token says so and installs nothing"
  $said = & build/donutwall-windows-amd64.exe install -hub http://127.0.0.1:8110 -token wrong-wrong-wrong | Out-String
  Want 1 $LASTEXITCODE 'exit code'
  Want $true ($said -match 'does not accept this token') 'reason'
  $failed = $false
  try { & $install -hub http://127.0.0.1:8110 -token wrong-wrong-wrong } catch { $failed = "$_" -match 'not installed' }
  Want $true $failed 'failure of the script'
  Want $false (Test-Path "$place\agent.json") 'something installed'

  Write-Host "`n=== the line from the README"
  & $install -hub http://127.0.0.1:8110 -token $env:DONUTWALL_TOKEN -id desk -name 'My Desktop'
  $m = (State).m.desk
  Want 'My Desktop' $m.name 'name'
  Want $true $m.online 'online'
  Want $true ($m.cpu -ge 0 -and $m.mem.total -gt 1e9 -and $m.disks.Count -gt 0 -and $m.cores.Count -gt 0) 'the numbers'
  Want $true ((Get-ItemProperty $run).DonutWall -like '*donutwall-agent.exe" agent -config*') 'start at login'

  Write-Host "`n=== again without options: an update that keeps everything"
  & $install
  Want 'My Desktop' (State).m.desk.name 'name'
  Want 1 (@(Get-Process donutwall-agent).Count) 'number of collectors'

  Write-Host "`n=== remove it"
  & "$place\donutwall-agent.exe" uninstall | Out-Host
  Want 0 $LASTEXITCODE 'exit code'
  Want 0 (State).order.Count 'number of machines'
  Want $null (Get-ItemProperty $run).DonutWall 'start at login'
  Want $false (Test-Path "$place\agent.json") 'settings left behind'
} finally {
  Stop-Process $hub, $files -Force -ErrorAction SilentlyContinue
}
