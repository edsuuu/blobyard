# Primeiras tarefas

Cada item cabe em um pull request. Diga na issue qual vai pegar.

## Testar outros clientes

Rodar criar bucket, enviar (inclusive em partes), listar, baixar e apagar, e registrar o que falhar. Um script em `compat/` vale mais que um relato.

- rclone, restic, mc e s3cmd.
- SDKs Java, .NET e Rust.

## Funções

- **CORS** por bucket, para envio direto do navegador de outra origem.
- **Bucket público** para leitura anônima, desligado por padrão.
- **Métricas** no formato do Prometheus.
- **Reconstrução do índice** a partir dos cabeçalhos dos segmentos. Atenção: o cabeçalho não diz o número da parte nem a versão atual (`docs/formato.md`).
- **Guia de migração do MinIO**, testado no CI contra um MinIO real.

## Limites para tirar

- **Remoção adiada com contagem de leitores**, para um GET longo de objeto em partes não ser cortado por sobrescrita.
- **Reserva que desconta os envios em curso**, para envios simultâneos não passarem dela.
- **Encerrar a sessão anterior** do console quando o mesmo navegador entra de novo.
