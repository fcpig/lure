[CmdletBinding()]
param(
  [switch] $SkipWeb,
  [string] $Version = (Get-Date -Format 'yyyy.MM.dd')
)

$ErrorActionPreference = 'Stop'
$repositoryRoot = Split-Path -Parent $PSScriptRoot

$arguments = @((Join-Path $repositoryRoot 'scripts/build-release.mjs'))
if ($SkipWeb) {
  $arguments += '--skip-web'
}

$names = @('GOOS', 'GOARCH', 'VERSION', 'GOCACHE')
$previous = @{}
foreach ($name in $names) {
  $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

try {
  $env:GOOS = 'linux'
  $env:GOARCH = 'amd64'
  $env:VERSION = $Version
  $env:GOCACHE = Join-Path $repositoryRoot '.build-gocache'

  & node @arguments
  if ($LASTEXITCODE -ne 0) {
    throw "Release build failed with exit code $LASTEXITCODE."
  }
}
finally {
  foreach ($name in $names) {
    [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process')
  }
}
