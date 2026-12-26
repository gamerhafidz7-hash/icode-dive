@echo off
powershell.exe -NoProfile -File "%~dp0scripts\start-live1.ps1" %*
if errorlevel 1 pause
