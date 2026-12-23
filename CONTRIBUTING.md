# Como contribuir

Comece pelas [primeiras tarefas](docs/primeiras-tarefas.md). Para mudança grande (formato em disco, dependência nova, operação S3 nova), abra uma issue antes.

## Preparar

Go 1.27.5, Node 24, PHP 8.2 ou mais novo com Composer, Python 3.10 ou mais novo (ou `uv`), `openssl` e `curl`. Os testes usam as portas 4160 a 4169 em `127.0.0.1`.

```sh
make ci          # go vet, testes com -race, SDKs oficiais e AWS CLI
make site-check  # página estática
```

`make matriz` regenera `docs/compatibilidade.md` (demora). O teste do console no navegador é `node qa/console.mjs` e precisa do Chrome (`CHROME=/caminho` se não for o do macOS); o da página é `node qa/pagina.mjs`.

## Regras

- O menor código que resolve. A única dependência de produção é o bbolt.
- Correção de defeito vem com um teste que falha sem ela.
- O que toca a ordem de gravação precisa passar pela simulação de queda (`internal/store/crash_test.go`). Leia `docs/arquitetura.md`.
- Não edite à mão `docs/compatibilidade.md` e `docs/medicoes.md`.
- Textos para pessoas em português do Brasil. Sem caminhos pessoais, segredos ou dados reais em arquivo, print ou commit.
- Só descreva como funcionando o que você executou.

Contribuições entram sob a licença Apache-2.0.
