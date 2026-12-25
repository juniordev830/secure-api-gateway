# Candidato interno 0.1.1

Gateway HTTP local, Go na versão de `go.mod`, sem dependências de produção
externas à biblioteca padrão. Não é distribuição licenciada: a licença autoral
continua indefinida. O pacote não inclui credenciais, dados, binários ou SDK.

No clone, com Go e Python 3 já disponíveis:

```sh
python3 scripts/package_candidate.py /tmp/gateway-candidato.zip
python3 scripts/test_candidate.py
go test -run '^$' -bench BenchmarkGatewayHealth -benchmem -count 5
```

O destino deve ser novo. O manifesto cobre hashes SHA-256; duas gerações
com os mesmos arquivos são idênticas. O teste confere a extração, compila
sem buscar dependências e executa um teste HTTP real exclusivamente em
loopback, medindo cinco lotes de dez requisições após aquecimento, sem ultrapassar a cota. O benchmark mede apenas a rota de saúde e alocações do handler,
incluindo o recorder, não a capacidade do proxy em produção.

As respostas de rotas protegidas recebem `Cache-Control: no-store`, inclusive
falhas locais; cabeçalhos e trailers de cache do upstream nesse campo são descartados, inclusive trailers não anunciados. Outros trailers são preservados.
Não protege logs/caches de terceiros que ignorem a diretiva. Antes de expor
serviço, são necessários TLS, autenticação por cliente, revisão da topologia,
observabilidade e demais controles operacionais. Não há armazenamento durável;
a janela de limite é volátil. Para reverter, mantenha fontes anteriores e
recompile sem publicar externamente; não reintroduza cache de dados privados.
