# Requires -Version 5.1
[CmdletBinding()]
param(
    # Kept for compatibility. Local preview is now the default mode.
    [switch]$Dev,
    # Build and run the embedded single-file binary on :8080.
    [switch]$Bundle,
    # Force a rebuild of the all-in-one binary (bin\lure.exe).
    [switch]$Rebuild,
    # Use a separate local database, built-in attachments and no cloud services.
    [switch]$LocalDemo
)

$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$serverDir = Join-Path $root 'apps\server'
$binDir = Join-Path $root 'bin'
if ($LocalDemo) { $binDir = Join-Path $binDir 'local-demo' }
$logDir = Join-Path $binDir 'runtime-logs'
$env:GOCACHE = Join-Path $root '.gocache'
$env:COREPACK_HOME = if ($env:COREPACK_HOME) { $env:COREPACK_HOME } else { Join-Path $root '.build-corepack' }

New-Item -ItemType Directory -Force -Path $env:GOCACHE, $logDir, $binDir | Out-Null

function Test-TcpPort([int]$Port) {
    $client = New-Object System.Net.Sockets.TcpClient
    try {
        $connection = $client.BeginConnect('127.0.0.1', $Port, $null, $null)
        return $connection.AsyncWaitHandle.WaitOne(250) -and $client.Connected
    }
    catch {
        return $false
    }
    finally {
        $client.Close()
    }
}

function Get-PortOwner([int]$Port) {
    $connection = Get-NetTCPConnection -LocalAddress 127.0.0.1 -LocalPort $Port -State Listen -ErrorAction SilentlyContinue |
        Select-Object -First 1
    if (-not $connection) {
        $connection = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue |
            Select-Object -First 1
    }
    return $connection.OwningProcess
}

function Test-HttpReady([string]$Url) {
    try {
        $response = Invoke-WebRequest -Uri $Url -UseBasicParsing -TimeoutSec 5 -MaximumRedirection 3
        return $response.StatusCode -ge 200 -and $response.StatusCode -lt 400
    }
    catch {
        return $false
    }
}

function Show-LogTail([string]$LogFile, [int]$Lines = 30) {
    if (-not (Test-Path $LogFile)) {
        Write-Host "  (no log file at $LogFile)" -ForegroundColor DarkGray
        return
    }
    $tail = Get-Content $LogFile -Tail $Lines -ErrorAction SilentlyContinue
    if ($tail) {
        Write-Host "----- last $Lines lines of $LogFile -----" -ForegroundColor Yellow
        $tail | ForEach-Object { Write-Host "  $_" -ForegroundColor DarkYellow }
    }
}

function Wait-HttpReady([string]$Url, [string]$ServiceName, [string[]]$LogFiles = @(), [int]$TimeoutSeconds = 120, [System.Diagnostics.Process]$Process = $null) {
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    Write-Host "Waiting for $ServiceName at $Url (up to $TimeoutSeconds s)..." -ForegroundColor Cyan -NoNewline
    do {
        if (Test-HttpReady $Url) {
            Write-Host ' ready.' -ForegroundColor Green
            return
        }
        if ($Process -and $Process.HasExited) {
            Write-Host ''
            Write-Host "$ServiceName exited with code $($Process.ExitCode) before becoming ready." -ForegroundColor Red
            foreach ($log in $LogFiles) {
                Show-LogTail $log
            }
            throw "$ServiceName failed to start."
        }
        Start-Sleep -Milliseconds 500
        Write-Host '.' -NoNewline -ForegroundColor Cyan
    } while ((Get-Date) -lt $deadline)
    Write-Host ''

    $port = [int]([regex]::Match($Url, ':(\d+)/').Groups[1].Value)
    $owner = Get-PortOwner $port
    Write-Host "$ServiceName did not become ready within $TimeoutSeconds seconds." -ForegroundColor Red
    if ($owner) {
        Write-Host "Port $port is currently owned by PID $owner." -ForegroundColor Red
    }
    foreach ($log in $LogFiles) {
        Show-LogTail $log
    }
    throw "$ServiceName failed to start."
}

function Assert-Command([string]$Name, [string]$Message) {
    if (-not (Get-Command $Name -ErrorAction SilentlyContinue)) {
        throw $Message
    }
}

function Invoke-Pnpm {
    param([Parameter(ValueFromRemainingArguments)] [string[]] $Arguments)
    & corepack pnpm @Arguments
}

function Ensure-NodeDependencies {
    $nodeModules = Join-Path $root 'node_modules'
    $modulesManifest = Join-Path $nodeModules '.modules.yaml'
    $nextCli = Join-Path $root 'apps\web\node_modules\next\dist\bin\next'
    $requiredFiles = @(
        $nextCli,
        (Join-Path $root 'apps\web\node_modules\typescript\bin\tsc'),
        (Join-Path $root 'apps\web\node_modules\eslint\bin\eslint.js'),
        (Join-Path $root 'apps\e2e\node_modules\@playwright\test\cli.js')
    )
    $dependencyInputs = @(
        (Join-Path $root 'pnpm-lock.yaml'),
        (Join-Path $root 'package.json'),
        (Join-Path $root 'apps\web\package.json'),
        (Join-Path $root 'apps\e2e\package.json'),
        (Join-Path $root 'packages\contracts\package.json')
    ) | Where-Object { Test-Path -LiteralPath $_ }

    # A manifest can survive an interrupted install or a linker-layout change.
    # Test readability, not just existence: on Windows a stale pnpm junction
    # or ACL-broken package file can pass Test-Path and still fail at runtime.
    $dependenciesAreUsable = $true
    foreach ($requiredFile in $requiredFiles) {
        if (-not (Test-Path -LiteralPath $requiredFile -PathType Leaf)) {
            $dependenciesAreUsable = $false
            break
        }
        try {
            $stream = [System.IO.File]::OpenRead($requiredFile)
            $stream.Dispose()
        }
        catch {
            $dependenciesAreUsable = $false
            break
        }
    }
    $dependenciesAreCurrent = (Test-Path -LiteralPath $modulesManifest) -and $dependenciesAreUsable
    if ($dependenciesAreCurrent) {
        $manifestTime = (Get-Item -LiteralPath $modulesManifest).LastWriteTimeUtc
        $dependenciesAreCurrent = -not ($dependencyInputs |
            Where-Object { (Get-Item -LiteralPath $_).LastWriteTimeUtc -gt $manifestTime })
    }
    if ($dependenciesAreCurrent) { return }

    $repairInstall = (Test-Path -LiteralPath $modulesManifest) -and -not $dependenciesAreUsable
    $installMessage = if ($repairInstall) {
        'Repairing incomplete Node dependencies...'
    }
    else {
        'Installing Node dependencies (first run or dependency change)...'
    }
    Write-Host $installMessage -ForegroundColor Cyan
    $previousCI = $env:CI
    $env:CI = 'true'
    try {
        $installArguments = @('install', '--frozen-lockfile', '--reporter=append-only')
        if ($repairInstall) {
            # A normal install can report "Already up to date" while leaving
            # an ACL-broken package file or stale workspace link untouched.
            # Force pnpm to recreate the linker layout, without deleting the
            # whole node_modules tree ourselves.
            $installArguments += '--force'
        }
        Invoke-Pnpm @installArguments
        if ($LASTEXITCODE -ne 0) { throw 'pnpm install failed.' }
    }
    finally {
        if ($null -eq $previousCI) {
            Remove-Item Env:CI -ErrorAction SilentlyContinue
        }
        else {
            $env:CI = $previousCI
        }
    }
}

function Build-LocalAllInOne([string]$Output) {
    $webOut = Join-Path $root 'apps\web\out'
    $webDist = Join-Path $root 'apps\server\internal\webui\dist'

    Write-Host 'Building the local all-in-one binary (frontend + API)...' -ForegroundColor Cyan
    Invoke-Pnpm --config.verify-deps-before-run=false --filter @lure/web build
    if ($LASTEXITCODE -ne 0) { throw 'Web build failed.' }

    if (-not (Test-Path -LiteralPath (Join-Path $webOut 'index.html'))) {
        throw "Static web export was not generated at $webOut."
    }

    # dist/ is generated Go embed input. Recreate it so removed frontend files
    # cannot survive from an earlier build.
    if (Test-Path -LiteralPath $webDist) {
        Remove-Item -LiteralPath $webDist -Recurse -Force
    }
    New-Item -ItemType Directory -Force -Path $webDist | Out-Null
    Copy-Item -Path (Join-Path $webOut '*') -Destination $webDist -Recurse -Force

    Push-Location $serverDir
    try {
        # This is a Windows development binary. The release builder targets
        # Linux AMD64, so local startup compiles the server directly.
        & go build -trimpath -o $Output ./cmd/api
        if ($LASTEXITCODE -ne 0) { throw 'Go all-in-one build failed.' }
    }
    finally {
        Pop-Location
    }
}

function Get-LatestSourceWriteTime {
    $sourceRoots = @(
        (Join-Path $root 'apps\web'),
        (Join-Path $root 'apps\server')
    )
    $sourceFiles = @(
        (Join-Path $root 'package.json'),
        (Join-Path $root 'pnpm-lock.yaml'),
        (Join-Path $root 'pnpm-workspace.yaml')
    ) | Where-Object { Test-Path -LiteralPath $_ }
    $latest = [DateTime]::MinValue
    foreach ($sourceFile in $sourceFiles) {
        $writeTime = (Get-Item -LiteralPath $sourceFile).LastWriteTime
        if ($writeTime -gt $latest) { $latest = $writeTime }
    }
    foreach ($sourceRoot in $sourceRoots) {
        if (-not (Test-Path -LiteralPath $sourceRoot)) { continue }
        $candidate = Get-ChildItem -LiteralPath $sourceRoot -Recurse -File -ErrorAction SilentlyContinue |
            Where-Object { $_.FullName -notmatch '\\(node_modules|\.next|out|dist|tmp|bin|\.git)\\' } |
            Sort-Object LastWriteTime -Descending |
            Select-Object -First 1
        if ($candidate -and $candidate.LastWriteTime -gt $latest) {
            $latest = $candidate.LastWriteTime
        }
    }
    return $latest
}

function Import-DotEnv([string]$Path, [string]$OnlyKey) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    foreach ($line in Get-Content -LiteralPath $Path) {
        $value = $line.Trim()
        if (-not $value -or $value.StartsWith('#')) { continue }
        $parts = $value.Split('=', 2)
        if ($parts.Count -ne 2) { continue }
        $name = $parts[0].Trim()
        if ($OnlyKey -and $name -ne $OnlyKey) { continue }
        $content = $parts[1].Trim()
        if (($content.StartsWith("'") -and $content.EndsWith("'")) -or ($content.StartsWith('"') -and $content.EndsWith('"'))) {
            $content = $content.Substring(1, $content.Length - 2)
        }
        # Keep explicit system/service environment variables authoritative.
        if ($name -and -not (Test-Path -LiteralPath "Env:$name")) {
            Set-Item -Path "Env:$name" -Value $content
        }
    }
}

Assert-Command 'go' 'Go was not found. Install Go 1.25.x and add go.exe to PATH.'
Assert-Command 'corepack' 'Corepack was not found. Install Node.js 22 and enable the bundled Corepack.'
Assert-Command 'node' 'node was not found. Install Node.js 22 and add node.exe to PATH.'

if ($Rebuild) { $Bundle = $true }
if ($Dev -and $Bundle) {
    throw 'Use either -Bundle or the default preview mode, not both.'
}

function Initialize-LocalDemoDatabase([string]$ServerExecutable) {
    # Production deployments must never receive demo accounts implicitly.
    if ($env:APP_ENV -eq 'production') { return }

    $databasePath = Join-Path $binDir 'lure.db'
    if (Test-Path -LiteralPath $databasePath) { return }

    if (-not $env:DEMO_ACCOUNT_PASSWORD) {
        if ($LocalDemo) { throw 'Set DEMO_ACCOUNT_PASSWORD in apps/server/.env for local demo.' }
        return
    }
    Write-Host 'Initializing the local demo database...' -ForegroundColor Cyan
    & $ServerExecutable seed-demo
    if ($LASTEXITCODE -ne 0) { throw 'Demo database initialization failed.' }
    Write-Host 'Local demo database ready.' -ForegroundColor Green
}

$packageManager = Get-Content (Join-Path $root 'package.json') -Raw | ConvertFrom-Json
$expectedPnpmVersion = ($packageManager.packageManager -replace '^pnpm@', '')
$actualPnpmVersion = (Invoke-Pnpm --version 2>$null).Trim()
if ($expectedPnpmVersion -and $actualPnpmVersion -and $actualPnpmVersion -ne $expectedPnpmVersion) {
    Write-Host "Warning: project expects pnpm $expectedPnpmVersion, but pnpm $actualPnpmVersion is active." -ForegroundColor Yellow
}

if ($LocalDemo) {
    if ((Test-TcpPort 8080) -or (-not $Bundle -and (Test-TcpPort 3000))) {
        throw 'Local demo needs free ports. Stop the previous preview before switching modes.'
    }
    # Do not import the normal server or reuse its cloud credentials.
    @(Get-ChildItem Env:) | Where-Object { $_.Name -match '^(ARENA_|CHALLENGE_ASSETS_|AI_)' } |
        ForEach-Object { [Environment]::SetEnvironmentVariable($_.Name, $null, 'Process') }
    $env:APP_ENV = 'development'
    $env:HTTP_ADDR = '127.0.0.1:8080'
    $env:AI_ENABLED = 'false'
    $env:NEXT_PUBLIC_LURE_API_BASE_URL = '/api/v1/'
    $env:ARENA_PROVIDER = 'memory'
    Import-DotEnv (Join-Path $serverDir '.env') 'ADMIN_PASSWORD'
    Import-DotEnv (Join-Path $serverDir '.env') 'DEMO_ACCOUNT_PASSWORD'
    Write-Host 'Local demo: bin\local-demo, memory arena, AI disabled.' -ForegroundColor Cyan
}
else {
    Import-DotEnv (Join-Path $serverDir '.env')
}
if (($env:APP_ENV -ne 'production') -and (!$env:ARENA_PROVIDER -or $env:ARENA_PROVIDER -eq 'memory') -and
    !$env:CHALLENGE_ASSETS_LOCAL_DIR -and !$env:CHALLENGE_ASSETS_OSS_ENDPOINT -and !$env:CHALLENGE_ASSETS_OSS_BUCKET -and
    !$env:CHALLENGE_ASSETS_OSS_ACCESS_KEY -and !$env:CHALLENGE_ASSETS_OSS_SECRET_KEY) {
    $env:CHALLENGE_ASSETS_LOCAL_DIR = Join-Path $root 'deploy\challenge-assets'
}

# Local runtime data is resolved beside the executable by the server. This
# keeps the binary, SQLite database, backups and logs under bin\ regardless of
# the caller's current working directory.
$env:DATABASE_DSN = 'file:lure.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate'
$env:DATABASE_BACKUP_DIR = 'data/backups'

if (-not $Bundle) {
    # --- Dev mode: API-only binary on :8080 + `next dev` on :3000 ------------
    $env:APP_ENV = 'development'
    if (-not $LocalDemo) { $env:HTTP_ADDR = ':8080' }
    $env:DATABASE_DRIVER = 'sqlite'
    $env:CORS_ALLOWED_ORIGINS = 'http://localhost:3000'
    $env:AUTH_SESSION_COOKIE = 'lure_session'
    $env:AUTH_SESSION_TTL = '12h'
    $env:AUTH_COOKIE_SECURE = 'false'

    $serverExe = Join-Path $binDir 'lure-server.exe'
    $apiOutLog = Join-Path $logDir 'lure-api.out.log'
    $apiErrLog = Join-Path $logDir 'lure-api.err.log'
    $webOutLog = Join-Path $logDir 'lure-web.out.log'
    $webErrLog = Join-Path $logDir 'lure-web.err.log'

    $apiReadyUrl = 'http://127.0.0.1:8080/api/v1/health/ready'
    if (Test-TcpPort 8080) {
        if (-not (Test-HttpReady $apiReadyUrl)) {
            throw "Port 8080 is occupied by PID $(Get-PortOwner 8080), but it is not a healthy Lure API. Stop that process or free the port, then retry."
        }
        Write-Host 'API is already running and healthy; reusing it.' -ForegroundColor Yellow
    }
    else {
        Ensure-NodeDependencies
        Write-Host 'Building API server binary...' -ForegroundColor Cyan
        Push-Location $serverDir
        try {
            & go build -o $serverExe ./cmd/api
            if ($LASTEXITCODE -ne 0) { throw 'Go API build failed.' }
        }
        finally {
            Pop-Location
        }
        # Initialize a fresh local database before starting the API. Existing
        # databases are left untouched so local work is not reset on restart.
        Initialize-LocalDemoDatabase $serverExe
        Start-Process -FilePath $serverExe `
            -WorkingDirectory $serverDir `
            -WindowStyle Minimized `
            -RedirectStandardOutput $apiOutLog `
            -RedirectStandardError $apiErrLog
        Wait-HttpReady $apiReadyUrl 'API' @($apiOutLog, $apiErrLog) 60
        Write-Host 'API ready: http://localhost:8080/api/v1' -ForegroundColor Green
    }

    if (Test-TcpPort 3000) {
        if (-not (Test-HttpReady 'http://127.0.0.1:3000/')) {
            throw "Port 3000 is occupied by PID $(Get-PortOwner 3000), but it is not responding as the Lure web app. Stop that process or free the port, then retry."
        }
        Write-Host 'Web app is already running and responding; reusing it.' -ForegroundColor Yellow
    }
    else {
        Ensure-NodeDependencies
        $env:NEXT_PUBLIC_LURE_API_BASE_URL = 'http://localhost:8080/api/v1/'
        # Start pnpm directly instead of going through `cmd /c`. The shell
        # wrapper made quoting/redirection fragile and allowed Next to bind to
        # a different host or port than the readiness probe expects.
        $pnpmCommand = (Get-Command corepack -ErrorAction Stop).Source
        $webProcess = Start-Process -FilePath $pnpmCommand `
            -WorkingDirectory (Join-Path $root 'apps\web') `
            -WindowStyle Minimized `
            -RedirectStandardOutput $webOutLog `
            -RedirectStandardError $webErrLog `
            -ArgumentList 'pnpm', '--config.verify-deps-before-run=false', 'dev', '--hostname', '127.0.0.1', '--port', '3000' -PassThru
        Wait-HttpReady 'http://127.0.0.1:3000/' 'Web app (dev)' @($webOutLog, $webErrLog) 180 $webProcess
        Write-Host 'Web app ready (dev mode): http://localhost:3000/' -ForegroundColor Green
    }

    Start-Process 'http://localhost:3000/'
    Write-Host ''
    Write-Host 'Lure is running (dev mode).' -ForegroundColor Green
    Write-Host '  Site : http://localhost:3000/'
    Write-Host '  API  : http://localhost:8080/api/v1'
    Write-Host '  Logs : bin\runtime-logs\'
    exit 0
}

# --- Default: single all-in-one binary on :8080 -----------------------------
$releaseExe = Join-Path $binDir 'lure.exe'
$outLog = Join-Path $logDir 'lure.out.log'
$errLog = Join-Path $logDir 'lure.err.log'
$sourceWriteTime = Get-LatestSourceWriteTime
$binaryIsStale = (Test-Path -LiteralPath $releaseExe) -and
    ((Get-Item -LiteralPath $releaseExe).LastWriteTime -lt $sourceWriteTime)

# Fail before the expensive frontend/Go build when another service owns the
# port. A healthy Lure process is handled below and may be restarted after a
# rebuild; an unrelated process cannot be fixed safely by this script.
$readyUrl = 'http://127.0.0.1:8080/api/v1/health/ready'
$portIsInUse = Test-TcpPort 8080
if ($portIsInUse -and -not (Test-HttpReady $readyUrl)) {
    $portOwner = Get-PortOwner 8080
    $portProcess = if ($portOwner) { Get-Process -Id $portOwner -ErrorAction SilentlyContinue } else { $null }
    $portPath = if ($portProcess -and $portProcess.Path) { $portProcess.Path } else { 'unknown executable' }
    throw "Port 8080 is occupied by PID $portOwner ($portPath), but it is not a healthy Lure service. Stop that process or free the port, then retry."
}

if ($Rebuild -or -not (Test-Path $releaseExe) -or $binaryIsStale) {
    Ensure-NodeDependencies
    if ($binaryIsStale) {
        Write-Host 'Source files are newer than bin\lure.exe; rebuilding the local binary...' -ForegroundColor Cyan
    }
    Build-LocalAllInOne $releaseExe
}
else {
    Write-Host 'Using existing bin\lure.exe (it is newer than the source; pass -Rebuild to force a rebuild).' -ForegroundColor Yellow
}

# Prepare a fresh local database before launching the all-in-one binary.
Initialize-LocalDemoDatabase $releaseExe

if (Test-TcpPort 8080) {
    if (-not (Test-HttpReady $readyUrl)) {
        throw "Port 8080 is occupied by PID $(Get-PortOwner 8080), but it is not a healthy Lure service. Stop that process or free the port, then retry."
    }
    $owner = Get-PortOwner 8080
    $ownerProcess = if ($owner) { Get-Process -Id $owner -ErrorAction SilentlyContinue } else { $null }
    $ownerIsOldLure = $ownerProcess -and
        $ownerProcess.Path -and
        ([IO.Path]::GetFullPath($ownerProcess.Path) -eq [IO.Path]::GetFullPath($releaseExe)) -and
        ($ownerProcess.StartTime -lt (Get-Item -LiteralPath $releaseExe).LastWriteTime
    )
    if ($ownerIsOldLure) {
        Write-Host 'A previous Lure process is running an older binary; restarting it...' -ForegroundColor Cyan
        Stop-Process -Id $owner -ErrorAction Stop
        $deadline = (Get-Date).AddSeconds(10)
        while (Test-TcpPort 8080) {
            if ((Get-Date) -ge $deadline) { throw 'The previous Lure process did not stop within 10 seconds.' }
            Start-Sleep -Milliseconds 250
        }
        Start-Process -FilePath $releaseExe `
            -WorkingDirectory $root `
            -WindowStyle Minimized `
            -RedirectStandardOutput $outLog `
            -RedirectStandardError $errLog
        Wait-HttpReady $readyUrl 'Lure' @($outLog, $errLog) 60
        Write-Host 'Lure restarted with the latest build.' -ForegroundColor Green
    }
    else {
        Write-Host 'Lure is already running and healthy; reusing it.' -ForegroundColor Yellow
    }
}
else {
    # The single binary migrates its database on start. The local script has
    # already prepared demo records when this is a fresh non-production run.
    Start-Process -FilePath $releaseExe `
        -WorkingDirectory $root `
        -WindowStyle Minimized `
        -RedirectStandardOutput $outLog `
        -RedirectStandardError $errLog
    Wait-HttpReady $readyUrl 'Lure' @($outLog, $errLog) 60
}

Start-Process 'http://localhost:8080/'
Write-Host ''
Write-Host 'Lure is running (single-file mode).' -ForegroundColor Green
Write-Host '  Site : http://localhost:8080/'
Write-Host '  Logs : bin\runtime-logs\lure.out.log / lure.err.log'
Write-Host '  Stop : close the minimized lure.exe console window,'
Write-Host '          or run: Stop-Process -Id (Get-NetTCPConnection -LocalPort 8080 -State Listen).OwningProcess'
