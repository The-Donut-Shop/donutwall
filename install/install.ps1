# Puts this PC on a donutwall: downloads the collector, checks it and installs it for the current user, without admin rights.
#
#   & ([scriptblock]::Create((irm https://github.com/The-Donut-Shop/donutwall/releases/latest/download/install.ps1))) -hub http://192.168.1.10:8110 -token ...
#
# "donutwall add" on the hub prints this line with everything filled in. The options go to "donutwall install".
# Run it again to update: the settings stay, and no options are needed.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # the progress bar slows downloads down a lot
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$version = '1.0.0' # the release that this script belongs to
$from = if ($env:DONUTWALL_FROM) { $env:DONUTWALL_FROM } else { "https://github.com/The-Donut-Shop/donutwall/releases/download/v$version" }
$file = 'donutwall-windows-amd64.exe'
$dir = Join-Path ([IO.Path]::GetTempPath()) ('donutwall-' + [guid]::NewGuid())
New-Item -ItemType Directory $dir | Out-Null
try {
  Invoke-WebRequest "$from/$file" -OutFile "$dir\$file" -UseBasicParsing
  Invoke-WebRequest "$from/SHA256SUMS" -OutFile "$dir\SHA256SUMS" -UseBasicParsing
  $line = Select-String -Path "$dir\SHA256SUMS" -Pattern "[ *]$file$"
  if (-not $line -or $line.Line.Split(' ')[0] -ne (Get-FileHash "$dir\$file" -Algorithm SHA256).Hash) { throw 'The download is damaged, please try again.' }
  # The program has no window of its own. Only at the end of a pipe does PowerShell wait for it and show what it says.
  & "$dir\$file" install @args | Out-Host
  if ($LASTEXITCODE) { throw 'It is not installed, see above.' }
} finally {
  Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
}
