<?php

declare(strict_types=1);

// Primeiro contato do AWS SDK for PHP v3 com o blobyard. Quem roda é compat/go/fumaca_test.go.

use Aws\S3\S3Client;

require __DIR__ . '/vendor/autoload.php';

function check(bool $passed, string $message): void
{
    if (! $passed) {
        fwrite(STDERR, "fumaca.php: {$message}\n");
        exit(1);
    }
}

$certificate = (string) getenv('BLOBYARD_CA');
$client = new S3Client([
    'endpoint' => (string) getenv('BLOBYARD_ENDPOINT'),
    'region' => 'us-east-1',
    'use_path_style_endpoint' => true,
    'http' => ['verify' => $certificate === '' ? true : $certificate],
]);
$bucket = 'fumaca-php';
$key = 'pasta/com espaço + é.bin';
$content = random_bytes(300_000);
// O macOS põe U+202F antes de AM e PM no nome da captura de tela. O SDK assina espaço Unicode como
// veio, até na ponta, e troca tab por espaço.
$metadata = ['dono' => 'x', 'espacos' => "\u{202F}a\tb\u{A0}", 'nome' => "Captura 10.00\u{202F}PM.png"];

$client->createBucket(['Bucket' => $bucket]);
$client->putObject([
    'Bucket' => $bucket,
    'Key' => $key,
    'Body' => $content,
    'ContentEncoding' => 'gzip',
    'Metadata' => $metadata,
]);

// decode_content desligado: o conteúdo é aleatório e só diz ser gzip.
$received = $client->getObject(['Bucket' => $bucket, 'Key' => $key, '@http' => ['decode_content' => false]]);
check((string) $received['Body'] === $content, 'o conteúdo voltou diferente');
check($received['ContentEncoding'] === 'gzip', 'Content-Encoding voltou como ' . $received['ContentEncoding']);
check($received['Metadata'] === $metadata, 'metadado voltou como ' . json_encode($received['Metadata'], JSON_THROW_ON_ERROR));

echo "fumaca.php: passou\n";
