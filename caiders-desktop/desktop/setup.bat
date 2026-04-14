@echo off
echo ============================================
echo  LeafDetector Desktop - Setup
echo ============================================
echo.

where go >nul 2>&1
if %ERRORLEVEL% NEQ 0 (
    echo ERROR: Go is not installed or not in PATH.
    echo Download from: https://go.dev/dl/
    pause
    exit /b 1
)

where gcc >nul 2>&1
if %ERRORLEVEL% NEQ 0 (
    echo ERROR: GCC (C compiler) not found. Fyne requires CGo.
    echo Install MSYS2 from: https://www.msys2.org/
    echo Then run: pacman -S mingw-w64-ucrt-x86_64-gcc
    echo And add C:\msys64\ucrt64\bin to your PATH.
    pause
    exit /b 1
)

echo Go version:
go version
echo.
echo Downloading dependencies...
go mod download
go mod tidy
echo.
echo Setup complete. Run build.bat to compile.
pause
