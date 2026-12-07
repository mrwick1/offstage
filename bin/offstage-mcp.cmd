@echo off
rem Keep stdout for MCP. The installer verifies and repairs the full payload.
setlocal DisableDelayedExpansion
set "root=%~dp0.."
if defined OFFSTAGE_BIN_DIR goto managed
if defined OFFSTAGE_VERSION goto default
if exist "%LOCALAPPDATA%\offstage\bin\offstage.exe" goto default
if exist "%LOCALAPPDATA%\offstage\bin\release.tsv" goto default
rem An independent installation on PATH owns its own executables.
set "bin="
for /f "delims=" %%b in ('where offstage.exe 2^>nul') do if not defined bin set "bin=%%b"
if defined bin goto serve

:default
set "OFFSTAGE_BIN_DIR=%LOCALAPPDATA%\offstage\bin"
:managed
powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%root%\install.ps1" -BinaryOnly <nul 1>&2
if errorlevel 1 exit /b 1
set "bin=%OFFSTAGE_BIN_DIR%\offstage.exe"

:serve
"%bin%" mcp
exit /b %errorlevel%
