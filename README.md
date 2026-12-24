# IOBrasil · Coleta de dados públicos

Dois comandos Go alimentam a [API de CNPJ](https://github.com/iobrasil/cnpj). `receita` descobre a competência e baixa os arquivos mensais da Receita Federal. `complementos` coleta registros de pessoas jurídicas para triagem de fornecedores.

Requer Go 1.25 ou posterior e acesso HTTPS aos portais para a coleta real. Os testes usam a biblioteca padrão e amostras locais.

## Ver o inventário antes de baixar

```powershell
go run ./cmd/receita -listar
go run ./cmd/receita -listar -competencia 2026-12
```

A primeira consulta mostra os meses disponíveis. A segunda confere os nomes e tamanhos dos 37 ZIPs do mês. Em dezembro de 2026 os arquivos compactados somavam aproximadamente 7,92 GB.

## Coletar e usar na API

Execute a partir deste repositório com `cnpj` ao lado. A primeira linha baixa a competência completa mais recente. Use um diretório privado com espaço para o download, as versões retidas e o banco indexado. Interrompa o fluxo se um comando retornar erro.

```powershell
go run ./cmd/receita -out ../coleta
go run ./cmd/complementos -fonte pncp -competencia 2026-07-01 -paginas 1 -out ../coleta/pncp.jsonl
Set-Location ../cnpj
go run ./cmd/import -manifest ../coleta/latest.json -data ./data
go run ./cmd/enrich -input ../coleta/pncp.jsonl -data ./data
go run ./cmd/server -data ./data
```

O manifesto `latest.json` só muda após verificação de inventário, tamanho e integridade. Arquivos concluídos podem ser reutilizados em uma nova execução. O JSONL de cada fonte identifica sua competência, origem e cobertura. Uma página do PNCP representa uma amostra parcial.

Para experimentar a API sem baixar bases, entre no repositório `cnpj` e execute `go run ./cmd/server -demo`.

## Operação e verificação

- [Coleta mensal, retomada, armazenamento e retenção](docs/receita.md)
- [CEIS, CNEP, PGFN União, PGFN FGTS e PNCP](docs/fontes-complementares.md)
- [Importação e consultas na API](https://github.com/iobrasil/cnpj#readme)

```powershell
go test -count=1 ./...
go vet ./...
go build ./cmd/...
```

As consultas de triagem são informativas. A ausência de um registro na carga não comprova regularidade cadastral ou fiscal.
