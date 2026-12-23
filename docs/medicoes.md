# Medições

Geradas por `make medir` em 2026-12-23. Não edite à mão. São números de uma máquina de desenvolvimento dividida com outros processos: servem de referência, não de promessa nem de comparação.

## Máquina

| | |
|---|---|
| Processador | Apple M2, 8 núcleos |
| Memória | 24 GiB |
| Sistema | macOS 27.2.1, darwin/arm64 |
| Go | go1.27.5, servidor e cliente com GOMAXPROCS=2 |
| Carga média (1, 5 e 15 min) | antes 53.38 64.32 49.49, depois 69.87 68.17 52.08 |

## Memória do servidor

Pico de memória residente do processo ao enviar e baixar um objeto de 1 GiB. O limite do critério é 200 MiB.

| Envio | Pico |
|---|---|
| multipart pelo gerenciador do SDK Go | 27 MiB |
| um PUT | 17 MiB |

## Vazão

SDK Go em HTTP, cliente e servidor na mesma máquina, por `127.0.0.1`. O cliente não calcula SHA-256 nem checksum do corpo, para o número ser o do servidor, que calcula o MD5 e o hash por bloco, faz `fsync` antes de responder e confere cada bloco na leitura. O GET vem logo depois do PUT, então o arquivo está no cache do sistema: não é velocidade de disco. 1 MB = 1.000.000 de bytes.

| Operação | Resultado |
|---|---|
| PUT de 64 KiB, 1 cliente(s), 1000 objetos | 53 por segundo |
| PUT de 64 KiB, 8 cliente(s), 1000 objetos | 101 por segundo |
| PUT de 1 GiB, mediana de 3 (menor e maior) | 218 MB/s (187 a 245) |
| GET de 1 GiB, mediana de 3 (menor e maior) | 818 MB/s (636 a 961) |
