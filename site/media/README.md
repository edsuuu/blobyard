# Mídias da página

Gravadas do produto rodando. `make site-check MEDIA=1` exige todas, com os PNG de pelo menos 800 px de largura. Sem `MEDIA=1`, só o vídeo pode faltar; a seção dele some da página enquanto isso.

| Arquivo | O que mostra |
|---|---|
| `objects-light.png`, `objects-dark.png` | objetos de um bucket; primeira dobra da página e capa do vídeo |
| `versions-light.png`, `versions-dark.png` | versões de um objeto |
| `health-768-light.webp`, `health-768-dark.webp` | tela de saúde |
| `objects-375-light.webp`, `objects-375-dark.webp` | os objetos em tela de 375 px |
| `versions-375-light.webp`, `versions-375-dark.webp` | as versões em tela de 375 px |
| `health-375-light.webp`, `health-375-dark.webp` | a saúde em tela de 375 px |
| `buckets-375-light.webp`, `buckets-375-dark.webp` | os buckets em tela de 375 px |
| `objects-768-light.webp`, `objects-768-dark.webp` | os objetos em tela de 768 px |
| `versions-768-light.webp`, `versions-768-dark.webp` | as versões em tela de 768 px |
| `buckets-768-light.webp`, `buckets-768-dark.webp` | os buckets em tela de 768 px |
| `demo.mp4` | fluxo no console, com mais de 10 segundos |

Até 700 px de largura a página usa os de 375 px, e daí até 1000 px os de 768, sem encolher a letra nem cortar na lateral. Acima de 1000 px os buckets voltam ao de 375, ao lado da saúde de 768, para os dois saírem em tamanho legível. Os WebP têm o dobro de pontos da medida no nome. Objetos, versões e buckets têm 375 x 812 e 768 x 900, e o `site.css` corta a sobra de baixo: confira os cortes ao regravar. A saúde vai inteira, do título ao último envio pendente, e o `height` dela no `index.html` é o que o `gravar.mjs` imprime. Os PNG têm 1440 x 900.

Para regravar: `node qa/gravar.mjs` (precisa do Chrome e do ffmpeg). Ele sobe um blobyard em pasta temporária, preenche com dados fictícios, troca um byte para a saúde mostrar o dano e grava tudo desta pasta.
