# Mídias da página

Gravadas do produto rodando. `make site-check MEDIA=1` exige todas, com os PNG de pelo menos 800 px de largura. Sem `MEDIA=1`, só o vídeo pode faltar; a moldura dele some da página enquanto isso.

| Arquivo | O que mostra |
|---|---|
| `objects-light.png`, `objects-dark.png` | objetos de um bucket, com o pátio na borda direita |
| `objects-768-light.webp`, `objects-768-dark.webp` | os objetos em tela de 768 px |
| `objects-375-light.webp`, `objects-375-dark.webp` | os objetos em tela de 375 px |
| `health-768-light.webp`, `health-768-dark.webp` | tela de saúde inteira |
| `health-375-light.webp`, `health-375-dark.webp` | o começo da saúde em tela de 375 px |
| `drawer-375-light.webp`, `drawer-375-dark.webp` | a gaveta de um objeto em tela de 375 px |
| `drawer-light.png`, `drawer-dark.png` | a gaveta em tela larga; a clara é a capa do vídeo, e as duas estão no README |
| `demo.mp4` | fluxo no console, com mais de 10 segundos |

Até 700 px de largura a página usa os de 375 px, e daí até 1000 px os de 768, sem encolher a letra. Os WebP têm o dobro de pontos da medida no nome: 375 x 812 e 768 x 900. A saúde de 768 vai do título ao último envio pendente, e o `height` dela no `index.html` é o que o `record.mjs` imprime. Os PNG têm 1440 x 900.

Para regravar: `node qa/record.mjs` (precisa do Chrome e, para o vídeo, do ffmpeg). Ele sobe um blobyard em pasta temporária, preenche com dados fictícios, troca um byte para a saúde mostrar o dano e grava tudo desta pasta. `node qa/record.mjs yard` reescreve só os contêineres e o link assinado de `site/index.html`, lidos do mesmo servidor, sem abrir navegador; `prints` e `film` gravam só os prints ou só o vídeo.
