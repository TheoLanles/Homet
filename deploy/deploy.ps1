# Déploie Homet sur le VPS : compile pour Linux, copie le binaire + les plugins, redémarre le service.
#   .\deploy\deploy.ps1 -Server mon-vps.example.org
param(
  [Parameter(Mandatory = $true)] [string] $Server,
  [string] $User = 'deploy',
  [int]    $Port = 22,
  [string] $Key  = "$HOME\.ssh\homet_deploy",
  [string] $Arch = 'amd64'      # arm64 si le VPS est en ARM
)
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot -Parent)

$sshOpts = @('-i', $Key, '-p', $Port, '-o', 'IdentitiesOnly=yes', '-o', 'BatchMode=yes')
$scpOpts = @('-i', $Key, '-P', $Port, '-o', 'IdentitiesOnly=yes', '-o', 'BatchMode=yes')
$remote  = "$User@$Server"

Write-Host '1/4 Compilation (linux/'$Arch')...'
$env:GOOS = 'linux'; $env:GOARCH = $Arch; $env:CGO_ENABLED = '0'
$stamp = Get-Date -Format 'yyyy-MM-ddTHH:mm'
try { go build -trimpath -ldflags "-s -w -X main.buildDate=$stamp" -o tmp/homet-linux . } finally { Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue }
if ($LASTEXITCODE -ne 0) { throw 'La compilation a échoué.' }

Write-Host '2/4 Envoi du binaire...'
& scp @scpOpts tmp/homet-linux "${remote}:/opt/homet/homet.new"
if ($LASTEXITCODE -ne 0) { throw 'scp a échoué.' }

if (Test-Path plugins) {
  Write-Host '3/4 Envoi des plugins...'
  $files = Get-ChildItem plugins -Filter *.js -File
  if ($files) { & scp @scpOpts ($files.FullName) "${remote}:/opt/homet/plugins/"; if ($LASTEXITCODE -ne 0) { throw 'scp plugins a échoué.' } }
}

Write-Host '4/4 Redémarrage...'
& ssh @sshOpts $remote 'chmod 755 /opt/homet/homet.new && mv /opt/homet/homet.new /opt/homet/homet && sudo systemctl restart homet && sleep 1 && sudo systemctl is-active homet'
if ($LASTEXITCODE -ne 0) {
  & ssh @sshOpts $remote 'sudo journalctl -u homet -n 50 --no-pager'
  throw 'Le service ne tourne pas, voir les logs ci-dessus.'
}
Write-Host 'Déployé.' -ForegroundColor Green
