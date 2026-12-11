@echo off
setlocal
REM Keel UI is CGO-free on Windows; CGO is kept enabled for toolchain consistency.
REM Keel fork is pinned by go.mod's replace directive to the local keel-fork directory.

where go >nul 2>&1
if errorlevel 1 (
    echo [Error] Go toolchain not found in PATH.
    pause
    exit /b 1
)

pushd "%~dp0"
REM Fail early on vet/test errors so a broken build is never launched.
go vet ./... || (popd & pause & exit /b 1)
go test ./... || (popd & pause & exit /b 1)
go build -trimpath -ldflags "-H=windowsgui -s -w" -o Forkdesk.exe . || (popd & pause & exit /b 1)
REM Console-subsystem helper: a GUI exe cannot open CONIN$ inside ConPTY.
go build -trimpath -ldflags "-s -w" -o forkdesk-pty.exe ./cmd/forkdesk-pty || (popd & pause & exit /b 1)
Forkdesk.exe %*
popd
