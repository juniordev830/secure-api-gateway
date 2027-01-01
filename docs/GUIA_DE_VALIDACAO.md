# Operação e qualidade — Secure API Gateway

## Escopo existente

Reverse proxy Go com upstream fixo local, autenticação Bearer e limite por IP com capacidade de memória limitada.

## Código e testes

`gateway.go`, `cmd/gateway/main.go`, `gateway_test.go`, `go.mod`.

## Reprodução local

`go test -race ./...`; definir `GATEWAY_TOKEN` forte e `GATEWAY_UPSTREAM` local antes de `go run ./cmd/gateway`.

Ao alterar funcionalidade, registrar no PR os comandos executados e os resultados; não tratar verificações não executadas como aprovadas.

## Cenários a incluir na regressão

- Encerramento local por cancelamento: requisição ativa completa antes da saída;
  no prazo expirado a conexão e o contexto ativo são encerrados e há erro.
- Múltiplos cabeçalhos `Authorization` e rota protegida sem token.
- Um ou mais espaços ASCII no esquema Bearer, sem aceitar separadores de
  tabulação, outros caracteres de espaço ou credenciais incorretas.
- Carga alta e saturação dos 4.096 buckets, sem crescimento adicional do mapa.
- Reutilização de bucket expirado e limpeza periódica de entradas antigas.
- Cabeçalhos encaminhados, upstream indisponível (502 genérico, no-store e logs sem endereço interno) e IP spoofado. Resposta 503 do upstream mantém seu corpo e Retry-After.
- Resposta interrompida durante a leitura: um trailer malformado sintético não aparece nos logs; permanece um diagnóstico genérico. O status HTTP já enviado não pode ser reescrito.
- Candidato ZIP: lista de fontes Go e testes completa, reconstrução idêntica
  após extração e suíte com detector de corridas executada sem baixar
  dependências; troca ou alteração detectável de fonte durante a leitura, inclusive de uma fonte já coletada, e inclusão de arquivo Go fora da lista durante a coleta abortam antes da criação; falha de escrita remove o ZIP incompleto sem alterar
  outros candidatos, permitindo nova tentativa. Use `python3 scripts/test_candidate.py`.

## Riscos e evolução

O limite de buckets evita crescimento ilimitado de memória, mas pode recusar novos IPs com `429` enquanto o mapa estiver cheio. O rate limiting é em memória e por processo; não substitui proteção distribuída. Antes de produção, revisar timeouts, limites de payload, TLS, confiança no proxy e observabilidade.

### Checklist de entrega

- [ ] Novo comportamento ligado a caso de uso real.
- [ ] Testes e exemplo documentados, quando aplicável.
- [ ] Nenhum segredo ou dado de cliente adicionado.
- [ ] Código revisado em branch, sem merge automático.

### Query string

A suíte `TestQueryValidationPreservesValidRequests` comprova, em upstream local fictício, que parâmetros inválidos não são parcialmente enviados; valores Unicode, chaves repetidas, vazios e ponto e vírgula escapado preservam a query original. Não é validação semântica específica da API.

- Chamadas diretas ao handler: comprimento positivo declarado maior ou menor que o corpo, ou corpo ausente, recebe 400/no-store sem chegar ao upstream; comprimentos exatos e desconhecidos continuam aceitos.
