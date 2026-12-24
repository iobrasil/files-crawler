# Fontes complementares para triagem de CNPJ

A coleta produz evidências por estabelecimento para o [dossiê de CNPJ](https://github.com/iobrasil/cnpj). Uma ocorrência não prova irregularidade, impedimento vigente, dívida exigível ou pagamento. Ausência só faz sentido no escopo e na competência indicados. A triagem não emite certidão.

## Executar

Na raiz de `files-crawler`, com o Go do módulo e acesso HTTPS aos portais. Não há login nem chave na CLI. Para a CGU, escolha a data que aparece na página de download. O portal pode retirar extratos anteriores.

```powershell
go run ./cmd/complementos -fonte ceis -competencia 2026-12-23 -out ./dados/ceis.jsonl
go run ./cmd/complementos -fonte cnep -competencia 2026-12-23 -out ./dados/cnep.jsonl
go run ./cmd/complementos -fonte pncp -competencia 2026-07-01 -paginas 1 -tamanho 10 -out ./dados/pncp.jsonl
```

Os comandos abaixo podem baixar arquivos grandes. Confira o espaço para o ZIP temporário e para o novo JSONL enquanto a versão anterior existe. A União baixa os dois lotes em sequência. Para uma amostra local, use o terceiro comando sobre um recorte CSV do SIDA que mantenha o cabeçalho e registros inteiros.

```powershell
go run ./cmd/complementos -fonte pgfn_fgts -competencia 2026-Q3 -max-mib 64 -out ./dados/fgts.jsonl
go run ./cmd/complementos -fonte pgfn_uniao -competencia 2026-Q3 -max-mib 2048 -out ./dados/uniao.jsonl
go run ./cmd/complementos -fonte pgfn_uniao -competencia 2026-Q3 -lote sida -input ./amostra.csv -out ./dados/amostra.jsonl
```

* `-input` lê arquivo local em vez de usar a rede. Aceita ZIP oficial, CSV separado por ponto e vírgula (UTF-8 ou Latin-1) ou primeira página JSON do PNCP com o mesmo `-tamanho`. A competência e a URL oficial correspondente são declarações do operador. Use somente material daquela publicação. Todo arquivo local fica parcial. O instante de coleta nesse modo registra a leitura local.
* `-lote sida` ou `-lote prev` restringe a União e é obrigatório para arquivo local dessa fonte. Não importe os dois recortes avulsos em sequência para representar a União. O importador substitui a fonte inteira a cada importação. Para reunir ambos, use a coleta sem `-lote`.
* `-paginas` limita o PNCP a partir da primeira página. O padrão é 1, zero percorre todas as páginas do dia. `-tamanho` aceita 10 a 500, padrão 10. Há uma pausa de 300 ms entre páginas. O total e a numeração devem permanecer consistentes. Não há retentativas em caso de bloqueio ou falha.
* `-max-mib` limita cada arquivo a 32 MiB por padrão, até 8192 MiB. Cada página do PNCP admite no máximo 8 MiB. A leitura ZIP usa disco temporário, sem extrair caminhos, até 512 membros e 32 GiB expandidos por ZIP. A leitura CSV percorre um registro por vez com orçamento de 1 MiB, incluindo a leitura antecipada. O PNCP mantém uma página em memória.
* Repita o comando com o mesmo destino para substituir o retrato da fonte. A gravação usa temporário no diretório de destino, sincronização, fechamento e renomeação. Evite escritores simultâneos sobre o mesmo caminho. A primeira linha reserva 512 bytes com espaços JSON para finalizar a cobertura sem copiar toda a saída.

## Formato de entrada do dossiê

JSON Lines UTF-8. A primeira linha vale para todas as ocorrências. O exemplo é sintético.

```jsonl
{"fonte":"pgfn_uniao","origem":"https://dadosabertos.pgfn.gov.br/2026_trimestre_03/Dados_abertos_Sistema_SIDA.zip","competencia":"2026-Q3","coletado_em":"2026-12-24T09:00:00Z","cobertura":"parcial","escopo":"Inscrições de PJ na União, somente SIDA"}
{"cnpj":"12ABC34501DE35","referencia":"SIDA-0000000000001-PRINCIPAL","situacao":"Garantia | ATIVA AJUIZADA - GARANTIA - CARTA FIANCA","url":"https://dadosabertos.pgfn.gov.br/2026_trimestre_03/Dados_abertos_Sistema_SIDA.zip"}
```

| Cobertura | Interpretação |
|---|---|
| `completa` | Todos os lotes oficiais previstos foram lidos sem descartes incertos. Sem linha para aquele CNPJ significa sem ocorrência nesse retrato. |
| `parcial` | Recorte local, lote isolado da União, PNCP diário ou linhas sem vínculo seguro. Ausência é inconclusiva. O escopo registra páginas ou descartes quando aplicável. |
| `indisponivel` | A coleta falhou. O processo termina com erro, preserva o destino anterior e imprime os metadados da falha em stdout. |

A CLI também imprime os metadados em stdout no sucesso. Importe **o arquivo de saída** no sucesso e somente os metadados de falha se precisar sinalizar indisponibilidade. Não redirecione stdout para `-out`. Erros de argumentos podem não produzir metadados. Detalhes de erro ficam em stderr. Na raiz de `cnpj`, use `go run ./cmd/enrich -input ../files-crawler/dados/ceis.jsonl -data ./data`. A URL de cada ocorrência aponta ao ZIP ou à página consultada. A referência identifica o registro dentro da fonte. A página do PNCP pode mudar.

Somente tipo explícito de PJ e CNPJ completo com dois dígitos verificadores válidos, numérico ou alfanumérico. Preservam-se zeros à esquerda. Documentos mascarados ficam sem vínculo. Não se completam máscaras, raízes, dígitos ou nomes. O JSONL não copia nomes, CPF, observações, objeto, valores ou processos livres. O descarte de PF explícita está previsto no recorte PJ. Tipo desconhecido, documento inválido ou referência duvidosa reduzem a cobertura. Mudanças de cabeçalho ou de lote interrompem a publicação.

## Catálogo e amostras verificadas em 24/12/2026

### CGU

O [CEIS](https://portaldatransparencia.gov.br/download-de-dados/ceis) e o [CNEP](https://portaldatransparencia.gov.br/download-de-dados/cnep) disponibilizam ZIP por dia em `/download-de-dados/{fonte}/AAAAMMDD`. Os dois cadastros têm [atualização indicada a cada quatro horas](https://portaldatransparencia.gov.br/origem-dos-dados). A data de extração difere das datas de início e fim de uma sanção. O download público funcionou sem credencial e não encontrei cota específica das planilhas. A [API alternativa](https://portaldatransparencia.gov.br/api-de-dados) exige cadastro e token e informa 400 requisições/min das 06h às 23h59 e 700/min das 00h às 05h59. Não foi usada.

Uma linha por sanção, com `TIPO DE PESSOA=J`, `CPF OU CNPJ DO SANCIONADO`, `CÓDIGO DA SANÇÃO` e `CATEGORIA DA SANÇÃO`. A categoria é informativa, sem avaliação automática da vigência ou abrangência. Na verificação de integração de 24/12/2026, a CLI leu integralmente os ZIPs de 23/12/2026. O CEIS produziu 14.616 ocorrências e 14 descartes incertos. O CNEP produziu 1.856 ocorrências e 12 descartes incertos. As duas cargas foram aceitas pelo importador e ficaram parciais. Uma nova extração pode alterar esses totais.

### PGFN

O [catálogo trimestral](https://www.gov.br/pgfn/pt-br/assuntos/divida-ativa-da-uniao/transparencia-fiscal-1/dados-abertos) e o [dicionário XLSX](https://www.gov.br/pgfn/pt-br/assuntos/divida-ativa-da-uniao/transparencia-fiscal-1/arquivos-dados-abertos/dicionario_de_campos.xlsx) descrevem inscrições ativas da União e do FGTS. Downloads públicos, sem login ou cota explícita identificada. A União combina [SIDA](https://dadosabertos.pgfn.gov.br/2026_trimestre_03/Dados_abertos_Sistema_SIDA.zip) e [previdenciário](https://dadosabertos.pgfn.gov.br/2026_trimestre_03/Dados_abertos_Previdenciario.zip). Até 2026-Q2 o primeiro arquivo seguia o padrão `Dados_abertos_Nao_Previdenciario.zip`. O [FGTS](https://dadosabertos.pgfn.gov.br/2026_trimestre_03/Dados_abertos_FGTS.zip) é uma fonte separada. Outras convenções históricas podem exigir adaptação.

Uma linha representa o vínculo entre inscrição e devedor. Junção por `CPF_CNPJ` quando `TIPO_PESSOA` indica pessoa jurídica. Referência composta pelo sistema, `NUMERO_INSCRICAO` e papel em `TIPO_DEVEDOR`. Não some débitos por devedor porque uma inscrição pode envolver principal, corresponsável e solidário. A saída preserva `TIPO_SITUACAO_INSCRICAO` e `SITUACAO_INSCRICAO` juntos. Na amostra SIDA houve suspensão por decisão judicial, garantia e negociação no SISPAR sob benefício fiscal. Benefício fiscal por si só não determina negociação.

A validação usou faixas HTTP de 64 KiB do início de cada ZIP de 2026-Q3 e 8 KiB do fim para conferir os membros. Os CSVs temporários mantiveram somente os registros inteiros. O SIDA produziu 1.731 ocorrências PJ, das quais 221 suspensas por decisão judicial e uma em garantia. O previdenciário produziu 970 e teve um descarte incerto. O FGTS produziu 1.934, sendo 1.928 em cobrança e seis em benefício fiscal. Inscrições do FGTS incluem prefixos como `CS` mais UF e nove dígitos. Não foi baixada a base integral da PGFN.

### PNCP

A [consulta pública](https://www.gov.br/pncp/pt-br/acesso-a-informacao/copy_of_dados-abertos) dispensa cadastro. O [OpenAPI](https://pncp.gov.br/api/consulta/v3/api-docs) estabelece 10 a 500 registros por página. Não encontrei cota por minuto nem intervalo fixo de publicação. A coleta diária filtra a data de publicação, sujeita a retificações e atrasos dos órgãos.

Cada contrato ou empenho publicado é referenciado por `numeroControlePNCP`. A junção usa exclusivamente `niFornecedor` quando `tipoPessoa=PJ`. O CNPJ do órgão em `orgaoEntidade.cnpj`, o filtro `cnpjOrgao`, o prefixo da referência e o subcontratado não identificam o fornecedor principal. Na [primeira página de 01/07/2026](https://pncp.gov.br/api/consulta/v1/contratos?dataInicial=20260701&dataFinal=20260701&pagina=1&tamanhoPagina=10), os três primeiros fornecedores PJ eram distintos dos respectivos órgãos. A CLI produziu 9 ocorrências em 10 registros de uma página entre 832. O recorte diário permanece parcial mesmo ao percorrer todas as páginas ou receber HTTP 204. Não representa histórico completo, vigência, licitações ganhas ou execução financeira.

## Fontes avaliadas sem coleta

A [página do e-BEF](https://www.gov.br/receitafederal/pt-br/assuntos/orientacao-tributaria/cadastros/cnpj/beneficiarios-finais-para-entidades) direciona ao formulário e ao manual. Não identifiquei arquivo público ou API aberta de declarações individuais elegível para a junção. A [orientação da Receita sobre CNPJ de pessoa física](https://www.gov.br/receitafederal/pt-br/acesso-a-informacao/acoes-e-programas/programas-e-atividades/cnpj-da-pessoa-fisica/cnpj-da-pessoa-fisica) descreve categorias como profissional autônomo e titular de serventia. A inscrição não altera a natureza da pessoa física. Não identifiquei base complementar pública própria dessas categorias. Reavaliar se houver publicação com dicionário e classificação inequívoca.

## Validação local

```powershell
go test -count=1 ./complementos ./cmd/complementos
go vet ./complementos ./cmd/complementos
```

Os testes usam diretórios temporários, ZIPs sintéticos e transporte HTTP simulado. Cobrem reexecução, preservação do destino em falhas, limites, máscaras, dígitos, papéis e situações da PGFN, CNPJ alfanumérico, paginação e distinção entre órgão e fornecedor. As verificações externas acima são separadas dos testes padrão.
