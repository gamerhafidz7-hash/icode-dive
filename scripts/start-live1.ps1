param([switch]$CheckOnly)
$ErrorActionPreference='Stop'
$root=Split-Path $PSScriptRoot
$base=Split-Path $root
$app=Join-Path $root 'desktop\release\win-unpacked\iCode Dive.exe'
$server=Join-Path $base 'dexter-desktop-agent\server\dexter_onnx_ws_server.py'
$model=Join-Path $base 'colab-llm\models\Dexter-1-0.8B-ONNX'
$python=Join-Path $env:LOCALAPPDATA 'Programs\Python\Python312\python.exe'
foreach ($file in @($app,$server,$python,$model)) {if (!(Test-Path -LiteralPath $file)){throw "Missing $file"}}
function Get-DiveListener {
 Get-NetTCPConnection -State Listen -LocalPort 8765 -ErrorAction SilentlyContinue | Select-Object -First 1
}
$listener=Get-DiveListener
if (!$listener) {
 $logs=Join-Path $env:LOCALAPPDATA 'Dexter\Logs'
 New-Item -ItemType Directory -Force -Path $logs | Out-Null
 $env:PYTHONIOENCODING='utf-8'
 $argLine='"'+$server+'" --model-dir "'+$model+'" --host 127.0.0.1 --port 8765 --variant fp16 --provider auto'
 $proc=Start-Process -FilePath $python -ArgumentList $argLine -WindowStyle Hidden -PassThru -RedirectStandardError "$logs\dive-$PID.log" -RedirectStandardOutput "$logs\dive-$PID.out"
 $limit=(Get-Date).AddSeconds(35)
 do {
 Start-Sleep -Milliseconds 400
 $listener=Get-DiveListener
 } until ($listener -or $proc.HasExited -or (Get-Date) -gt $limit)
 if(!$listener){throw "Dexter failed to start. See $logs\dive-$PID.log"}
}
$owner=Get-CimInstance Win32_Process -Filter "ProcessId=$($listener.OwningProcess)"
if ($listener.LocalAddress -ne '127.0.0.1' -or $owner.CommandLine -notmatch 'dexter_onnx_ws_server\.py') {throw 'Port 8765 is occupied by another service.'}
Write-Host "Dexter ready on localhost (PID $($owner.ProcessId))"
if (!$CheckOnly) {Start-Process -FilePath $app -WorkingDirectory (Split-Path $app)}
