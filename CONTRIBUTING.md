# Como contribuir

Comece pelas [primeiras tarefas](docs/primeiras-tarefas.md). Para mudança grande (formato em disco, dependência nova, operação S3 nova), abra uma issue antes.

## Preparar

Go 1.27.5, Node 24, PHP 8.2 ou mais novo com Composer, Python 3.10 ou mais novo (ou `uv`), `openssl` e `curl`. Os testes usam as portas 4160 a 4169 em `127.0.0.1`; `QA_PORT=4650` leva os de `qa/` para outra dezena.

```sh
make ci          # go vet, testes com -race, SDKs oficiais e AWS CLI
make site-check  # página estática
make screens     # console, página e design system no Chromium, Firefox e WebKit, pelo Playwright
```

`make matriz` regenera `docs/compatibilidade.md` (demora). O teste do console no navegador é `node qa/console.mjs` e precisa do Chrome (`CHROME=/caminho` se não for o do macOS).

`make screens` baixa os navegadores do Playwright na primeira vez. Ele abre cada tela e cada estado em 320, 375, 768, 1024, 1440 e 1920 px, nos dois temas, com e sem movimento reduzido. Dentro de `qa/`:

```sh
npx playwright test --project=firefox -g 'console: keys'            # uma tela em um motor
PRINTS=results/prints npx playwright test --project=chromium   # grava os prints para olhar
SITE_URL=https://exemplo/ npx playwright test -g 'página: site'     # confere a página publicada
```

Tela ou estado novo entra na lista `screens` de `qa/screens.spec.mjs`. O teste reprova por medida, não por comparação de imagem: olhe também os prints. Os de `docs/evidencias/design` são uma parte deles, copiada à mão.

`internal/console/web/yard.css` e `site/yard.css` são o mesmo arquivo: mude o do console e copie por cima do outro. Quem muda o console regrava as mídias com `node qa/record.mjs`; está explicado em `site/media/README.md`.

## Regras

- O menor código que resolve. A única dependência de produção é o bbolt.
- Correção de defeito vem com um teste que falha sem ela.
- O que toca a ordem de gravação precisa passar pela simulação de queda (`internal/store/crash_test.go`). Leia `docs/arquitetura.md`.
- Não edite à mão `docs/compatibilidade.md` e `docs/medicoes.md`.
- Textos para pessoas em português do Brasil. Sem caminhos pessoais, segredos ou dados reais em arquivo, print ou commit.
- Só descreva como funcionando o que você executou.

Contribuições entram sob a licença Apache-2.0.
