# Mídias da página

Gravadas do produto rodando. `make site-check MEDIA=1` exige todas, com os PNG de pelo menos 800 px de largura. Sem `MEDIA=1`, só o vídeo pode faltar; a seção dele some da página enquanto isso.

| Arquivo | O que mostra |
|---|---|
| `objetos-claro.png`, `objetos-escuro.png` | objetos de um bucket; primeira dobra da página e capa do vídeo |
| `versoes-claro.png`, `versoes-escuro.png` | versões de um objeto |
| `saude-768-claro.webp`, `saude-768-escuro.webp` | tela de saúde |
| `objetos-375-claro.webp`, `objetos-375-escuro.webp` | os objetos em tela de 375 px |
| `versoes-375-claro.webp`, `versoes-375-escuro.webp` | as versões em tela de 375 px |
| `saude-375-claro.webp`, `saude-375-escuro.webp` | a saúde em tela de 375 px |
| `buckets-375-claro.webp`, `buckets-375-escuro.webp` | os buckets em tela de 375 px |
| `objetos-768-claro.webp`, `objetos-768-escuro.webp` | os objetos em tela de 768 px |
| `versoes-768-claro.webp`, `versoes-768-escuro.webp` | as versões em tela de 768 px |
| `buckets-768-claro.webp`, `buckets-768-escuro.webp` | os buckets em tela de 768 px |
| `demo.mp4` | fluxo no console, com mais de 10 segundos |

Até 700 px de largura a página usa os de 375 px, e daí até 1000 px os de 768, sem encolher a letra nem cortar na lateral. Acima de 1000 px os buckets voltam ao de 375, ao lado da saúde de 768, para os dois saírem em tamanho legível. Os WebP têm o dobro de pontos da medida no nome. Objetos, versões e buckets têm 375 x 812 e 768 x 900, e o `site.css` corta a sobra de baixo: confira os cortes ao regravar. A saúde vai inteira, do título ao último envio pendente, e o `height` dela no `index.html` é o que o `gravar.mjs` imprime. Os PNG têm 1440 x 900.

Para regravar: `node qa/gravar.mjs` (precisa do Chrome e do ffmpeg). Ele sobe um blobyard em pasta temporária, preenche com dados fictícios, troca um byte para a saúde mostrar o dano e grava tudo desta pasta.
