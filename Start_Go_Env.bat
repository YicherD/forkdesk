@echo off
setlocal

where go >nul 2>&1
if errorlevel 1 (
    echo [Error] Go toolchain not found in PATH.
    pause
    exit /b 1
)

echo [Info] Go Version:
go version
cmd /k
