@echo off
setlocal

where go >nul 2>&1
if errorlevel 1 (
    echo [Error] Go toolchain not found in PATH.
    pause
    exit /b 1
)

for /f "tokens=4" %%V in ('findstr /c:"const Version" internal\version\version.go') do set "VER=%%~V"
if "%VER%"=="" set "VER=v0.1.0"

pushd "%~dp0"
go run github.com/tc-hib/go-winres@v0.3.1 simply ^
  --icon internal/ui/assets/app_icon.png ^
  --manifest gui ^
  --product-version %VER% ^
  --file-version %VER% ^
  --product-name Forkdesk ^
  --file-description "Forkdesk - a local ACP workspace" ^
  --original-filename Forkdesk.exe ^
  --arch amd64 || (popd & pause & exit /b 1)
echo Generated rsrc_windows_amd64.syso for %VER%
popd
