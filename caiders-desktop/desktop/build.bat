@echo off
echo ============================================
echo  LeafDetector Desktop - Build
echo ============================================
echo.

set CGO_ENABLED=1
set GOOS=windows
set GOARCH=amd64

echo Building LeafDetector.exe...
go build -ldflags="-H windowsgui -s -w" -o LeafDetector.exe .

if %ERRORLEVEL% == 0 (
    echo.
    echo Build successful!
    echo Output: %CD%\LeafDetector.exe
) else (
    echo.
    echo Build FAILED. See errors above.
)
echo.
pause
