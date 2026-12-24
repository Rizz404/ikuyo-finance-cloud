# Perintah pengembangan:
#   .\dev.ps1 generate
#   .\dev.ps1 migrate [up|down|status]
#   .\dev.ps1 test
#   .\dev.ps1 run
param(
    [Parameter(Mandatory)]
    [ValidateSet('generate', 'migrate', 'test', 'run')]
    [string]$Task,

    [ValidateSet('up', 'down', 'status')]
    [string]$Direction = 'up'
)

$ErrorActionPreference = 'Stop'

function Invoke-Step([scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

function Import-DotEnv {
    if (-not (Test-Path .env)) { throw '.env belum ada. Salin dari .env.example.' }
    foreach ($line in Get-Content .env) {
        if ($line -match '^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)$') {
            Set-Item "Env:$($Matches[1])" $Matches[2].Trim()
        }
    }
}

Push-Location $PSScriptRoot
try {
    switch ($Task) {
        'generate' {
            Invoke-Step { go generate ./... }
        }
        'migrate' {
            Import-DotEnv
            # Lewat environment supaya password tidak muncul di daftar proses.
            $env:GOOSE_DRIVER = 'postgres'
            $env:GOOSE_DBSTRING = $env:DATABASE_URL
            $env:GOOSE_MIGRATION_DIR = 'db/migrations'
            $tags = 'no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb'
            Invoke-Step { go run -tags $tags github.com/pressly/goose/v3/cmd/goose@v3.30.2 -env=none $Direction }
        }
        'test' {
            Invoke-Step { go vet ./... }
            Invoke-Step { go build ./... }
            if (Get-Command gcc -ErrorAction SilentlyContinue) {
                $env:CGO_ENABLED = '1'
                Invoke-Step { go test -race -count=1 ./... }
            }
            else {
                Write-Warning 'gcc tidak ada, jadi test dijalankan tanpa -race.'
                Invoke-Step { go test -count=1 ./... }
            }
        }
        'run' {
            Import-DotEnv
            Invoke-Step { go run ./cmd/server }
        }
    }
}
finally {
    Pop-Location
}
