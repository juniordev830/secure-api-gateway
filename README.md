# Secure API Gateway

**Navegação** · [Estado](#estado) · [Como executar](#como-executar) · [Testes](#testes) · [Código e estudo](docs/ENGENHARIA_REVERSA.md)

Gateway HTTP em Go com proxy reverso para um **upstream local e fixo**, token obrigatório e limite simples de 60 requisições/minuto por IP. A rota `/health` é pública e `/api/*` exige exatamente um cabeçalho `Authorization: Bearer TOKEN`; o esquema aceita um ou mais espaços ASCII antes do token, sem alterar o valor da credencial recebido pelo handler. Tabulação como separador e múltiplos valores de autorização são rejeitados.

## Estado

**MVP funcional de portfólio, limitado ao uso local.** A versão atual tem um upstream HTTP fixo, autenticação, limites e tratamento de falhas. Não é produto pronto para produção.

## Como executar

Use a versão do Go declarada em [go.mod](go.mod). O ponto de entrada é
`cmd/gateway`; o pacote na raiz contém o handler e os testes de proxy.

```bash
export GATEWAY_TOKEN="$(python -c 'import secrets;print(secrets.token_urlsafe(40))')"
export GATEWAY_UPSTREAM=http://127.0.0.1:9000
go run ./cmd/gateway
```

## Arquitetura

```mermaid
flowchart TD
    A["Cliente HTTP local"] --> B["cmd/gateway: servidor, timeouts e encerramento"]
    B --> C{"Rota"}
    C -->|health| H["200 público"]
    C -->|api| D["Validação de rota e query UTF-8; limite por IP"]
    D --> E["Token Bearer e limite de concorrência"]
    E --> F["Leitura limitada a 1 MiB"]
    F --> G["Confere comprimento declarado; proxy remove credenciais e força no-store"]
    G --> U["Upstream HTTP local fixo"]
    G -->|falha antes da resposta| X["502 genérico, no-store"]
    G -->|falha durante resposta| Y["Conexão interrompida, log genérico"]
    subgraph DISTR["Distribuição local"]
        S["Fontes autorizadas"] --> P["Empacotador · confere estabilidade de todas as fontes"]
        P --> T["ZIP privado · fsync, CRC e conferência final das fontes"]
        T -->|hard link exclusivo| Z["ZIP interno e manifesto SHA-256"]
    end
```

Teste a saúde sem autenticação: `curl http://127.0.0.1:8080/health`.
Com um serviço fictício escutando na porta 9000, use
`curl -H "Authorization: Bearer $GATEWAY_TOKEN" http://127.0.0.1:8080/api/check`.
O recurso precisa existir no upstream. Se este estiver indisponível, o gateway retorna 502 sem detalhes internos, com `Cache-Control: no-store`. Respostas HTTP do upstream (inclusive 503) são encaminhadas normalmente. Se a transferência falhar depois que a resposta começou, o gateway interrompe a conexão em vez de tentar trocar o código HTTP já enviado; os logs internos do proxy registram uma mensagem genérica, sem detalhes do erro de leitura (que podem conter dados do upstream).

Ao interromper o processo com Ctrl+C ou SIGTERM, o servidor deixa de aceitar
novas conexões e aguarda as requisições em curso por até 65 segundos. Se o prazo
expirar, fecha conexões restantes e termina com erro. Isso não garante conclusão
de operações do upstream nem persistência do limite em memória.

## Testes

```bash
go test -race ./...
go vet ./...
go build ./cmd/gateway
python3 scripts/test_candidate.py
```

O GitHub Actions executa testes, análise estática, compilação, validação
da suíte completa no candidato extraído e análise de vulnerabilidades
alcançáveis com `govulncheck@v1.11.0` em pushes e pull requests. Para reproduzir a última verificação:

```bash
go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
govulncheck ./...
```

A análise de vulnerabilidades consulta a base oficial do Go; resultados podem variar conforme novos avisos são publicados.

## Segurança e limitações

Escuta somente em `127.0.0.1`. Remove tokens e cookies ao encaminhar pedidos. Descarta `Forwarded`, `X-Real-IP` e todos os `X-Forwarded-*` enviados pelo cliente, inclusive campos não padronizados de identidade e roteamento; recria apenas `X-Forwarded-For`, `X-Forwarded-Host` e `X-Forwarded-Proto` com dados da conexão. O upstream não deve usar cabeçalhos de identidade não autenticados como substitutos de autorização.

O limitador mantém no máximo **4.096 buckets por processo**. Novos endereços recebem `429` quando esse limite está cheio; entradas expiradas são removidas em uma rotina de limpeza periódica (intervalo de 30 segundos), e a janela individual é reiniciada após um minuto. Esse comportamento evita crescimento ilimitado do mapa, mas é deliberadamente *fail-closed*: em um pico com muitas origens distintas, novos clientes podem ser temporariamente recusados. O rate limiting permanece em memória, por processo, e não coordena múltiplas réplicas.

Não é gateway público pronto. Se implantado atrás de outro proxy, o IP registrado será o do proxy anterior, não necessariamente o do usuário final.

## Evolução planejada

Adicionar roteamento configurável com allowlist, quotas distribuídas, TLS e observabilidade, antes de implantar em rede.

---

Projeto de Engenharia de Software mantido na conta [juniordev830](https://github.com/juniordev830).

## Verificação antes de contribuir

O [guia de validação](docs/GUIA_DE_VALIDACAO.md) descreve o estado do código, as verificações reproduzíveis e os riscos a observar ao revisar novas alterações.

Caminhos de API devem ser UTF-8 válidos e não conter caracteres de controle Unicode após decodificação. Rotas Unicode válidas (por exemplo, `/api/caf%C3%A9/`) continuam disponíveis, inclusive com query string. Caminhos rejeitados recebem 400 antes do encaminhamento ao upstream. A query também é validada integralmente: escapes inválidos, separadores ponto e vírgula não escapados e chaves/valores com UTF-8 inválido ou controles são recusados com 400, sem encaminhar partes do pedido. Chaves repetidas, ordem, valores vazios e Unicode válido são preservados; ponto e vírgula literal deve ser codificado como `%3B`.

O token de gateway deve ter de 32 a 4.096 caracteres, sem espaços nas extremidades nem controles. O proxy verifica integralmente o corpo antes de enviá-lo ao upstream: mesmo em requisições chunked ou sem `Content-Length`, um corpo acima de 1 MiB recebe HTTP 413 sem envio parcial ao serviço local. Em chamadas diretas ao handler, um comprimento positivo declarado que não corresponda ao corpo lido recebe HTTP 400 genérico antes do proxy; corpos de comprimento desconhecido continuam aceitos dentro do limite.

## Código e roteiro de estudo

Onde testaria os limites entre rota pública, rota protegida e upstream local? O [guia de engenharia reversa](docs/ENGENHARIA_REVERSA.md) reúne o mapa dos módulos e uma pergunta técnica baseada no projeto.

O gateway mantém uma cópia da URL validada, limita requisições antes da leitura do corpo e envia `WWW-Authenticate: Bearer realm="api"` nas respostas 401 e `Retry-After: 60` quando a cota de IP é atingida.

## Candidato interno e privacidade

Respostas de `/api/*`, mesmo recusadas, recebem `Cache-Control: no-store`;
a diretiva conflitante do upstream é descartada. Isso evita orientar caches a
armazenarem respostas protegidas, mas não controla caches que ignorem HTTP.
Veja o [guia do candidato 0.1.2](docs/CANDIDATO.md) para compilar e validar
um ZIP reproduzível de criação exclusiva (permissões POSIX 0600 ou mais
restritas), recusa de arquivos fonte ligados física ou simbolicamente ou maiores que
2 MiB por arquivo e 8 MiB no conjunto de fontes, conferidos pelo descritor e pela leitura, rejeição de alterações detectadas na origem durante essa leitura (incluindo troca do caminho) e nova conferência de todas as fontes e da lista Go antes de criar o ZIP,
gravação em diretório temporário privado e publicação exclusiva por hard link somente após sincronizar e validar o ZIP e reler as fontes (requer suporte do sistema de arquivos; uma interrupção abrupta pode deixar o temporário; não garante durabilidade após queda de energia) em diretório confiável
e testes completos, reconstrução a partir da
extração, teste de loopback, medição e reversão. A licença autoral
permanece indefinida; o pacote não constitui distribuição comercial.
