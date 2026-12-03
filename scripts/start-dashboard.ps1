$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
New-Item -ItemType Directory -Force data | Out-Null

$go = Get-Command go -ErrorAction SilentlyContinue
$goExe = if ($go) { $go.Source } else { 'C:\Program Files\Go\bin\go.exe' }

"$(Get-Date -Format s) building dashboard" | Out-File -Append -Encoding utf8 data\startup.log
& $goExe build -o dashboard.exe ./cmd/dashboard 2>&1 | Out-File -Append -Encoding utf8 data\startup.log
if ($LASTEXITCODE -ne 0) {
    "$(Get-Date -Format s) build failed, starting the previous build" | Out-File -Append -Encoding utf8 data\startup.log
}
if (-not (Test-Path dashboard.exe)) {
    exit 1
}

$stderrLog = Join-Path $root 'data\dashboard-process.stderr.log'
$crashLog = Join-Path $root 'data\crash.log'
$exe = Join-Path $root 'dashboard.exe'

while ($true) {
    "$(Get-Date -Format s) starting dashboard" | Out-File -Append -Encoding utf8 data\startup.log
    $startArgs = @{
        FilePath               = $exe
        WorkingDirectory       = $root
        NoNewWindow            = $true
        Wait                   = $true
        PassThru               = $true
        RedirectStandardError  = $stderrLog
        RedirectStandardOutput = Join-Path $root 'data\dashboard-process.stdout.log'
    }
    if ($args.Count -gt 0) { $startArgs.ArgumentList = $args }
    $proc = Start-Process @startArgs
    $code = $proc.ExitCode
    "$(Get-Date -Format s) dashboard exited with code $code" | Out-File -Append -Encoding utf8 data\startup.log
    if ($code -eq 0) { exit 0 }

    "=== $(Get-Date -Format s) exit code $code ===" | Out-File -Append -Encoding utf8 $crashLog
    Get-Content $stderrLog -Tail 80 -ErrorAction SilentlyContinue | Out-File -Append -Encoding utf8 $crashLog
    Start-Sleep -Seconds 10
}
