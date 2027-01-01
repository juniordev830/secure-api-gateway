# Candidato interno 0.1.2

Gateway HTTP local, Go na versão de `go.mod`, sem dependências de produção
externas à biblioteca padrão. Não é distribuição licenciada: a licença autoral
continua indefinida. O pacote não inclui credenciais, dados, binários ou SDK.

No clone ou no diretório extraído, com Go, compilador C compatível com
o detector de corridas do Go e Python 3 já disponíveis:

```sh
python3 scripts/package_candidate.py /tmp/gateway-candidato.zip
python3 scripts/test_candidate.py
go test -run '^$' -bench BenchmarkGatewayHealth -benchmem -count 5
```

O destino deve ser novo. Em POSIX é criado com modo 0600 (ou mais
restrito), não sobrescreve arquivos existentes nem segue links simbólicos
de destino. O empacotador exige arquivos fonte regulares sem links
simbólicos ou físicos, conferidos também pelo descritor aberto; cada fonte
está limitada a 2 MiB pelo tamanho do descritor e pela leitura efetiva;
o conjunto de fontes está limitado a 8 MiB.
Fontes maiores são recusadas antes de criar o ZIP, inclusive se crescerem
além do limite depois da conferência. O empacotador compara identidade,
tamanho, número de links e metadados de modificação do arquivo antes da
abertura, do descritor antes/depois da leitura e do caminho atual. Divergências
detectáveis cancelam a criação do ZIP antes da publicação. Após a coleta, verifica novamente os metadados de todas as fontes e a lista completa de arquivos Go, recusando mudanças em fontes já lidas ou novos arquivos Go não incluídos. Use somente
checkout e diretório de destino confiáveis; a inspeção não impede escritores
externos nem constitui snapshot atômico de todas as fontes, e a proteção por ACL no Windows depende
do ambiente. As regressões de pacote exercitam permissão de criação,
exclusividade, recusa de alias de fonte, limite exato de tamanho e crescimento
durante a leitura usando dados sintéticos, inclusive alterações pequenas e substituição do caminho durante uma leitura. Os testes também alteram uma fonte já coletada e adicionam um arquivo Go durante a coleta seguinte, confirmando que não se cria um ZIP inconsistente nesses casos.
O ZIP é escrito em diretório temporário privado no mesmo sistema de arquivos,
sincronizado com fsync, conferido por CRC, lista e conteúdo e publicado
somente após nova leitura das fontes mediante hard link exclusivo.
Os testes cobrem limite agregado, alteração durante a geração e falha de fsync.
Uma falha de escrita não deixa arquivo parcial no destino; se outra execução
criar o destino nesse intervalo, seu arquivo permanece intacto. A limpeza
normal remove o temporário; interrupções abruptas podem deixá-lo. Requer
suporte a hard links e diretório pai confiável; não garante durabilidade
após queda de energia. Os testes verificam visibilidade somente após
publicação, nova tentativa e preservação de destino concorrente.
O manifesto cobre hashes SHA-256; duas gerações
com os mesmos arquivos são idênticas. A lista explícita de fontes rejeita
qualquer arquivo Go ou teste de regressão não incluído (exceto diretórios
ocultos). O teste confere a extração, reconstrói o mesmo ZIP usando os
scripts incluídos, compila sem buscar dependências nem metadados Git do
diretório pai e executa a suíte Go
completa com o detector de corridas a partir das fontes extraídas. O teste
HTTP real exclusivamente em loopback usa vários espaços ASCII entre
`Bearer` e o token, medindo cinco lotes de dez requisições após
aquecimento, sem ultrapassar a cota. O benchmark mede apenas a rota de saúde e alocações do handler,
incluindo o recorder, não a capacidade do proxy em produção.

As respostas de rotas protegidas recebem `Cache-Control: no-store`, inclusive
falhas locais; cabeçalhos e trailers de cache do upstream nesse campo são descartados, inclusive trailers não anunciados. Outros trailers são preservados.
Falhas de cópia do corpo da resposta são registradas com mensagem genérica, sem o erro bruto do parser de trailers. Uma resposta já iniciada é interrompida, não substituída por um novo status.
Não protege logs/caches de terceiros que ignorem a diretiva. Antes de expor
serviço, são necessários TLS, autenticação por cliente, revisão da topologia,
observabilidade e demais controles operacionais. Não há armazenamento durável;
a janela de limite é volátil. Para reverter, mantenha fontes anteriores e
recompile sem publicar externamente; não reintroduza cache de dados privados.
