@echo off
setlocal

REM Double-click for the local preview with Next.js hot reload.
REM Use scripts\start-lure.ps1 -Bundle to build the single-file executable.
set "ROOT=%~dp0"

powershell -NoProfile -ExecutionPolicy Bypass -File "%ROOT%scripts\start-lure.ps1"
if errorlevel 1 (
  echo.
  echo Lure startup failed. See the message above.
  pause
)

endlocal
