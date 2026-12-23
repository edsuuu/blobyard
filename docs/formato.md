# Formato em disco (versão 1)

O bastante para tirar um objeto da pasta de dados sem o blobyard. A ordem de gravação e o motivo de cada escolha estão em `docs/arquitetura.md`.

## Pasta de dados

```
FORMAT      "blobyard 1\n"
index.db    bbolt: buckets, versões, envios em partes, chaves de acesso
tmp/        escritas em andamento (apagada quando o servidor inicia)
seg/00..ff/ segmentos; o nome tem 32 dígitos hexadecimais e a pasta são os dois primeiros
```

A chave do objeto nunca vira nome de arquivo. Os segredos das chaves extras ficam em claro no `index.db`: proteja a pasta e os backups dela.

## Segmento

```
BLOBYARDSEG1\n
{"bucket":"fotos","key":"a/b.jpg","kind":"object","block":1048576}\n
bloco (até 1 MiB) | SHA-256 do bloco (32 bytes) | bloco | SHA-256 | ...
```

`kind` é `object` (PUT simples ou cópia) ou `part` (uma parte de envio em partes). No JSON, `<`, `>` e `&` aparecem como `\u003c`, `\u003e` e `\u0026`. Um segmento não muda depois de gravado.

Para achar os segmentos de um objeto pelo cabeçalho:

```sh
grep -l '"key":"a/b.jpg"' dados/seg/*/*
```

## Índice

Cada bucket do S3 tem um bucket bbolt `o/<nome>`. A chave do registro é `chave do objeto`, um byte zero e a sequência invertida em 8 bytes (a versão mais nova vem primeiro). O valor é JSON seguido de 4 bytes de CRC-32C:

```json
{"id":"null","size":5242880,"etag":"…","modified":"…","segs":[{"id":"…","size":5242880}]}
```

`segs` é a lista, em ordem, dos segmentos do conteúdo. Um envio em partes tem um segmento por parte, e o cabeçalho não diz o número da parte: a ordem só está no índice. `marker` marca um marcador de exclusão.

## Extrair um objeto

Só com Python 3, com o servidor parado ou sobre uma cópia da pasta. O script procura os registros da chave dentro do `index.db`, confere o SHA-256 de cada bloco e grava um arquivo por versão achada, de qualquer bucket, dizendo de qual é. Marcadores de exclusão são pulados: um objeto apagado com versionamento ligado sai nas versões anteriores ao marcador.

```python
#!/usr/bin/env python3
"""Uso: extrair.py PASTA_DE_DADOS CHAVE"""
import hashlib, json, pathlib, re, sys

data, key = pathlib.Path(sys.argv[1]), sys.argv[2]
# O JSON não tem bytes de controle: a busca não atravessa de um registro para o outro.
# O (?=...) deixa um registro velho e truncado sem engolir o seguinte.
pattern = re.escape(key.encode()) + rb'\x00.{8}(?=(\{"id":[^\x00-\x1f]*?"segs":(?:null|\[[^\x00-\x1f]*?\])\}))'
records = dict.fromkeys(m.group(1) for m in re.finditer(pattern, (data / "index.db").read_bytes(), re.S))


def path(segment):
    return data / "seg" / segment["id"][:2] / segment["id"]


for number, raw in enumerate(records, 1):
    try:
        record = json.loads(raw)
        if record.get("marker"):
            continue
        segments, bucket = record["segs"] or [], "desconhecido"
        if segments:
            with open(path(segments[0]), "rb") as file:
                file.readline()
                header = json.loads(file.readline())
            if header["key"] != key:  # outra chave que termina igual
                continue
            bucket = header["bucket"]
        with open(f"extraido-{number}", "xb") as out:
            for segment in segments:
                with open(path(segment), "rb") as file:
                    file.readline(), file.readline()
                    left = segment["size"]
                    while left:
                        block = file.read(min(left, 1 << 20))
                        if not block or file.read(32) != hashlib.sha256(block).digest():
                            raise ValueError(f"bloco estragado em {segment['id']}")
                        out.write(block)
                        left -= len(block)
    except (OSError, ValueError) as error:
        print(f"extraido-{number}: incompleto: {error}")
        continue
    print(f"extraido-{number}: bucket {bucket}, versão {record['id']}, {record['size']} bytes, ETag {record['etag']}, {record['modified']}")
```

Limites do script:

- O `index.db` pode guardar páginas antigas ainda não reaproveitadas, então podem sair versões já apagadas. Confira data e ETag (o ETag de PUT simples é o MD5 do arquivo).
- Objeto de zero byte não tem segmento: sai como arquivo vazio, com bucket `desconhecido`, e pode vir de outra chave que termine igual (`a/foto.jpg` ao pedir `foto.jpg`).
- Sem versionamento, apagar remove os segmentos: se o registro antigo ainda estiver no índice, o script diz `incompleto`.
- Ele lê o `index.db` inteiro para a memória.
