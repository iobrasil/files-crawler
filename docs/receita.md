# Coleta mensal do CNPJ da Receita Federal

Execute os comandos na raiz de `files-crawler`, com a versão de Go indicada em `go.mod`. O coletor usa apenas a biblioteca padrão. O destino deve ser um diretório privado, gravável, de preferência em disco local com suporte à substituição atômica de arquivos por renomeação.

## Descobrir sem baixar

```powershell
go run ./cmd/receita -listar
go run ./cmd/receita -listar -competencia 2026-12
```

O primeiro comando lista as competências em ordem crescente. O segundo verifica o inventário e mostra os metadados disponíveis na origem. Ambos escrevem JSON na saída padrão, sem baixar ZIPs nem criar manifestos. O caminho local e o SHA-256 só existem após a coleta.

[Catálogo de dados abertos](https://dados.gov.br/dados/conjuntos-dados/cadastro-nacional-da-pessoa-juridica---cnpj) · [Compartilhamento CNPJ da Receita Federal](https://arquivos.receitafederal.gov.br/index.php/s/YggdBLfdninEJX9) · [WebDAV para compartilhamentos públicos do Nextcloud](https://docs.nextcloud.com/server/stable/user_manual/en/files/access_webdav.html)

A página do compartilhamento usa JavaScript. O coletor resolve `/index.php/s/TOKEN` ou `/s/TOKEN` como `/public.php/dav/files/TOKEN/`. Aceita também a URL direta da raiz WebDAV em `-origem`. Exige HTTPS, com exceção de HTTP em loopback para testes. Recusa redirecionamentos e credenciais embutidas. Uma mudança de protocolo exige adaptar o cliente.

A listagem usa `PROPFIND` com `Depth: 1` e `X-Requested-With: XMLHttpRequest`, espera HTTP 207 e lê os recursos XML com propriedades de status 200. Na raiz seleciona apenas pastas YYYY-MM. Na pasta mensal compara todos os itens com o inventário esperado e verifica o tamanho em bytes de cada arquivo. O download usa GET no endereço WebDAV de cada ZIP, com `If-Match` quando há ETag forte.

### Verificação real de 24/12/2026

Na raiz foram observadas 44 competências de 2023-05 a 2026-12. A listagem de 2026-12 retornou 37 ZIPs, somando 7.916.725.297 bytes. Conferimos as dez partes de cada grupo e os sete arquivos únicos.

| Nomes na origem | Tipo no manifesto |
| --- | --- |
| Empresas0.zip a Empresas9.zip | empresas |
| Estabelecimentos0.zip a Estabelecimentos9.zip | estabelecimentos |
| Socios0.zip a Socios9.zip | socios |
| Simples.zip (inclui MEI) | simples |
| Cnaes.zip | cnaes |
| Municipios.zip | municipios |
| Paises.zip | paises |
| Naturezas.zip | naturezas |
| Qualificacoes.zip | qualificacoes |
| Motivos.zip | motivos |

O único download real foi [Qualificacoes.zip de 2026-12](https://arquivos.receitafederal.gov.br/public.php/dav/files/YggdBLfdninEJX9/2026-12/Qualificacoes.zip), com 980 bytes e SHA-256 calculado `0200448a095a8e129a07c2b8f179a1e361a94f196bbd3132f7c77f3dd6fbd49d`. A leitura integral do ZIP e a conferência do CRC passaram. A carga integral foi simulada localmente. Os valores acima registram uma observação e podem mudar se a Receita republicar os dados.

## Coleta e operação mensal

Os comandos a seguir baixam a competência inteira. Reserve espaço para o total informado na listagem, revisões e competências retidas.

```powershell
go run ./cmd/receita -out D:\dados\receita -competencia 2026-12
go run ./cmd/receita -out D:\dados\receita
```

Sem `-competencia`, o coletor seleciona a pasta mais recente. Se ela estiver incompleta, termina com erro e mantém a última publicação. O manifesto completo aparece em stdout e em `DIR/latest.json`. Alertas saem em stderr com código de saída diferente de zero. Monitore também a competência em `latest.json` para detectar atraso de publicação na origem.

Para automatizar, compile com `go build -o receita.exe ./cmd/receita` e agende uma execução mensal de `receita.exe -out D:\dados\receita` com um único escritor por diretório. Configure repetição em caso de falha e confira se o mês esperado já apareceu. Se a Receita ainda não o publicou, rode novamente mais tarde. Para exigir um mês específico, passe `-competencia YYYY-MM` no agendador. O coletor não cria tarefas no sistema.

| Opção | Padrão | Efeito |
| --- | --- | --- |
| `-origem` | compartilhamento oficial acima | altera a raiz |
| `-tentativas` | 3 | 1 a 10 tentativas por requisição em erro de transporte, leitura interrompida, 408, 429 ou 5xx |
| `-timeout` | 2h | prazo por tentativa HTTP |
| `-max-arquivo` | 5368709120 | bytes por ZIP |
| `-max-total` | 17179869184 | soma dos bytes anunciados por competência, sem contar retransmissões |
| `-max-descompactado` | 68719476736 | soma dos bytes descompactados por ZIP |
| `-forcar` | desativado | ignora o progresso e baixa tudo novamente |

Os downloads são sequenciais. Cada tentativa grava um temporário e calcula SHA-256 durante a transferência. O tamanho deve coincidir com o WebDAV. A validação descompacta em fluxo para conferir tamanho e CRC de cada entrada, sem extrair no disco. Aceita de 1 a 1.000 arquivos regulares não vazios por ZIP e até 4 MiB de XML por listagem. O SHA-256 é calculado localmente. A Receita não forneceu SHA-256 no XML observado. A validação semântica dos registros cabe ao importador.

## Armazenamento, reexecução e retenção

- `DIR/YYYY-MM/<sha256>/<nome>.zip` armazena os objetos. Uma revisão com bytes diferentes recebe outro caminho e preserva a cópia já publicada.
- `DIR/YYYY-MM/.progresso.json` registra cada ZIP concluído. Repetir o comando reaproveita os arquivos com URL, tamanho e ETag forte iguais após conferir o SHA-256 local e os limites do ZIP. O download interrompido recomeça do início daquele arquivo. Sem ETag forte há novo download, mantendo o mesmo caminho se o conteúdo for idêntico.
- `DIR/YYYY-MM/manifesto.json` registra a coleta completa do mês. `DIR/latest.json` é o ponto de entrada do importador. Os caminhos dos dois manifestos são relativos a **DIR**. O JSON inclui `competencia`, `origem`, `observado_em` em UTC e `arquivos` com `tipo`, `nome`, `caminho`, `url`, `tamanho`, `sha256` e, se disponíveis, `etag` e `modificado_em`.
- Antes de publicar, o coletor repete a listagem e exige os mesmos nomes, tamanhos, URLs, ETags e datas. Grava e sincroniza cada manifesto em temporário no mesmo diretório e o renomeia, com `latest.json` por último. A troca é individual por arquivo. Uma falha de escrita do último mantém a versão anterior em uso.
- Reprocessar com `-competencia` publica a competência indicada em caso de sucesso, inclusive uma mais antiga. Para uma simulação ou carga histórica sem mudar a ativa, use outro `-out`. Para reler dados já publicados, entregue o `latest.json` diretamente ao importador.
- Não há expurgo automático. Restrinja o acesso aos ZIPs e defina a janela de retenção do serviço. Recomenda-se manter a competência ativa e pelo menos a anterior íntegra. Antes de coletar uma revisão que precise de histórico, arquive uma cópia do manifesto atual na raiz de saída. Remova objetos antigos apenas fora da coleta e da importação, após confirmar que nenhum manifesto retido ou progresso os referencia. Temporários `.baixando-*` e `.manifesto-*` podem sobrar após encerramento abrupto.

Se houver arquivo ausente, inesperado ou duplicado, confira a listagem na origem. Caso o layout tenha mudado oficialmente, revise `expectedInventory`, os testes e a compatibilidade do importador. Para truncamento ou CRC inválido, reexecute após verificar a origem e o espaço local. Use `-forcar` para descartar o reaproveitamento do progresso se necessário.

## Validação reproduzível

```powershell
go test -count=1 ./receita ./cmd/receita
go vet ./receita ./cmd/receita
go test -v -count=1 -run 'TestCollect|TestResume|TestFailureKeepsLastManifest|TestFailedRevision' ./receita
```

A suíte padrão usa HTTP local (`httptest`) e diretórios temporários. Para simular uma competência reduzida, sirva `PROPFIND` na raiz e em `/YYYY-MM/`, retornando XML DAV como em `receita/collect_test.go`. Preserve os 37 nomes, forneça o tamanho real dos ZIPs sintéticos e um ETag por versão. Faça GET de cada nome retornar um ZIP com uma entrada pequena. Para integrar com um importador, use registros fictícios no layout da tabela correspondente. A CLI aceita `-origem http://127.0.0.1:PORTA/` e mantém todas as exigências do inventário.

O teste real é opcional. Lista a raiz e 2026-12, limita a amostra a `Qualificacoes.zip` de até 64 KiB e a grava em diretório temporário. Não chama a coleta integral.

```powershell
$env:RECEITA_TESTE_REAL = '1'
try {
    go test -v -count=1 -run '^TestOfficialDomain$' ./receita
} finally {
    Remove-Item Env:RECEITA_TESTE_REAL
}
```
