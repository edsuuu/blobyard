<?php

declare(strict_types=1);

// A v1 inteira pelo AWS SDK for PHP v3, uma linha de resultado por operação, e à parte um envio pelo
// Flysystem, que é o caminho do Laravel e não é cliente oficial. Quem roda é compat/go/matriz_test.go.

use Aws\Exception\AwsException;
use Aws\Middleware;
use Aws\S3\MultipartUploader;
use Aws\S3\S3Client;
use Aws\Sdk;
use Composer\InstalledVersions;
use League\Flysystem\AwsS3V3\AwsS3V3Adapter;
use League\Flysystem\Filesystem;
use Psr\Http\Message\RequestInterface;

require __DIR__ . '/vendor/autoload.php';

// Os envios de 64 MiB guardam original e recebido na memória.
ini_set('memory_limit', '512M');

final class Matrix
{
    public int $failures = 0;

    /** @var list<string> */
    public array $hosts = [];

    public function report(string $operation, string $status, string $detail): void
    {
        $line = mb_substr((string) preg_replace('/\s+/', ' ', $detail), 0, 600);
        fwrite(STDOUT, implode("\t", ['resultado', $operation, $status, $line]) . "\n");
    }

    public function check(string $operation, Closure $test): void
    {
        try {
            $test();
        } catch (Throwable $exception) {
            $this->failures++;
            $this->report($operation, 'falhou', $exception->getMessage());

            return;
        }
        $this->report($operation, 'passou', '');
    }

    public function same(mixed $got, mixed $expected): void
    {
        if ($got === $expected) {
            return;
        }
        throw new RuntimeException('voltou ' . mb_substr(var_export($got, true), 0, 200) . ' e era ' . mb_substr(var_export($expected, true), 0, 200));
    }

    /** @throws RuntimeException */
    public function refused(string $code, Closure $request): void
    {
        try {
            $request();
        } catch (AwsException $exception) {
            $this->same($exception->getAwsErrorCode(), $code);

            return;
        }
        throw new RuntimeException("devia recusar com {$code} e aceitou");
    }

    /** @throws RuntimeException */
    public function refusedWith(int $status, Closure $request): void
    {
        try {
            $answer = $request();
        } catch (AwsException $exception) {
            $this->same($exception->getStatusCode(), $status);

            return;
        }
        // O SDK entrega 304 como resposta, sem exceção.
        $this->same($answer['@metadata']['statusCode'], $status);
    }

    // curl usa --path-as-is: sem ele, /./ e /../ saem da URL assinada antes do envio.

    /**
     * @param list<string> $arguments
     * @return array{string, string} status e corpo
     */
    public function curl(array $arguments): array
    {
        $command = ['curl', '--silent', '--show-error', '--path-as-is', '--write-out', "\n%{http_code}"];
        $certificate = (string) getenv('BLOBYARD_CA');
        if ($certificate !== '') {
            array_push($command, '--cacert', $certificate);
        }
        $process = proc_open([...$command, ...$arguments], [1 => ['pipe', 'w']], $pipes);
        $output = (string) stream_get_contents($pipes[1]);
        fclose($pipes[1]);
        $this->same(proc_close($process), 0);
        $position = (int) strrpos($output, "\n");

        return [substr($output, $position + 1), substr($output, 0, $position)];
    }
}

$matrix = new Matrix();
$style = (string) getenv('BLOBYARD_STYLE');
$certificate = (string) getenv('BLOBYARD_CA');

// connect guarda o host de cada requisição: é o que prova o estilo de endereço usado.
$connect = function (array $options = []) use ($matrix, $style, $certificate): S3Client {
    $connected = new S3Client($options + [
        'endpoint' => (string) getenv('BLOBYARD_ENDPOINT'),
        'region' => 'us-east-1',
        'use_path_style_endpoint' => $style === 'path',
        'http' => ['verify' => $certificate === '' ? true : $certificate],
    ]);
    $connected->getHandlerList()->appendSign(Middleware::tap(
        function ($command, RequestInterface $request) use ($matrix): void {
            $matrix->hosts[] = $request->getUri()->getHost();
        }
    ));

    return $connected;
};
$client = $connect();

$content = function (string $bucket, string $key, array $extra = []) use ($client): string {
    return (string) $client->getObject(['Bucket' => $bucket, 'Key' => $key] + $extra)['Body'];
};
$put = function (string $bucket, string $key, string $body) use ($client) {
    return $client->putObject(['Bucket' => $bucket, 'Key' => $key, 'Body' => $body]);
};
$keysOf = function (string $bucket) use ($client): array {
    return array_column($client->listObjectsV2(['Bucket' => $bucket])['Contents'] ?? [], 'Key');
};

$matrix->report('versão', 'passou', 'SDK for PHP v3 ' . Sdk::VERSION . ', PHP ' . PHP_VERSION
    . ', flysystem-aws-s3-v3 ' . InstalledVersions::getPrettyVersion('league/flysystem-aws-s3-v3'));

$source = 'matriz-origem';
$target = 'matriz-destino';

$matrix->check('CreateBucket', function () use ($matrix, $client, $source, $target): void {
    $client->createBucket(['Bucket' => $source]);
    $client->createBucket(['Bucket' => $target]);
    $matrix->refused('BucketAlreadyOwnedByYou', fn () => $client->createBucket(['Bucket' => $source]));
});
$matrix->check('HeadBucket', function () use ($client, $source): void {
    $client->headBucket(['Bucket' => $source]);
});
$matrix->check('ListBuckets', function () use ($matrix, $client): void {
    $matrix->same(count($client->listBuckets()['Buckets']), 2);
});
$matrix->check('GetBucketLocation', function () use ($matrix, $client, $source): void {
    // O blobyard responde vazio, como a AWS em us-east-1; o SDK PHP troca pelo nome da região.
    $matrix->same($client->getBucketLocation(['Bucket' => $source])['LocationConstraint'], 'us-east-1');
});
$matrix->check('GetBucketAcl', function () use ($matrix, $client, $source): void {
    $matrix->same(array_column($client->getBucketAcl(['Bucket' => $source])['Grants'], 'Permission'), ['FULL_CONTROL']);
});

$refusals = [
    ['segredo errado é recusado', 'SignatureDoesNotMatch', (string) getenv('AWS_ACCESS_KEY_ID'), 'outro-segredo-qualquer'],
    ['chave desconhecida é recusada', 'InvalidAccessKeyId', 'NAOEXISTE', (string) getenv('AWS_SECRET_ACCESS_KEY')],
];
foreach ($refusals as [$operation, $code, $access, $secret]) {
    $matrix->check($operation, function () use ($matrix, $connect, $source, $code, $access, $secret): void {
        $stranger = $connect(['credentials' => ['key' => $access, 'secret' => $secret]]);
        $matrix->refused($code, fn () => $stranger->listObjectsV2(['Bucket' => $source]));
    });
}

$document = 'conteúdo do documento';
$etag = '';
$matrix->check('PutObject', function () use ($matrix, $client, $source, $document, &$etag): void {
    $etag = $client->putObject([
        'Bucket' => $source, 'Key' => 'doc.txt', 'Body' => $document, 'ContentType' => 'text/plain', 'CacheControl' => 'max-age=60',
        'ContentDisposition' => 'inline', 'ContentLanguage' => 'pt-BR', 'Metadata' => ['dono' => 'x'],
    ])['ETag'];
    $matrix->same(strlen($etag), 34);
});
$matrix->check('HeadObject', function () use ($matrix, $client, $source, $document): void {
    $matrix->same((int) $client->headObject(['Bucket' => $source, 'Key' => 'doc.txt'])['ContentLength'], strlen($document));
});
$matrix->check('GetObject', function () use ($matrix, $content, $source, $document): void {
    $matrix->same($content($source, 'doc.txt'), $document);
});
$matrix->check('metadados e cabeçalhos preservados', function () use ($matrix, $client, $source): void {
    $head = $client->headObject(['Bucket' => $source, 'Key' => 'doc.txt']);
    $matrix->same(
        [$head['ContentType'], $head['CacheControl'], $head['ContentDisposition'], $head['ContentLanguage'], $head['Metadata']['dono']],
        ['text/plain', 'max-age=60', 'inline', 'pt-BR', 'x'],
    );
});
$matrix->check('x-amz-acl aceito no PUT e GetObjectAcl privada', function () use ($matrix, $client, $source): void {
    $client->putObject(['Bucket' => $source, 'Key' => 'acl', 'Body' => 'x', 'ACL' => 'public-read']);
    $grants = $client->getObjectAcl(['Bucket' => $source, 'Key' => 'acl'])['Grants'];
    $matrix->same(array_column(array_column($grants, 'Grantee'), 'Type'), ['CanonicalUser']);
});

$matrix->check('chave com espaço, acento, + e %', function () use ($matrix, $put, $keysOf, $content, $source): void {
    $key = 'pasta/com espaço + é %41.bin';
    $put($source, $key, 'especial');
    $matrix->same(in_array($key, $keysOf($source), true), true);
    $matrix->same($content($source, $key), 'especial');
});
$matrix->check('chave de 1024 bytes', function () use ($matrix, $put, $content, $source): void {
    $key = str_repeat('é', 512);
    $put($source, $key, 'longa');
    $matrix->same($content($source, $key), 'longa');
});
// a/b e b entram antes: uma chave normalizada cairia em cima deles.
$put($source, 'a/b', 'a/b');
$put($source, 'b', 'b');
$literalKeys = ['a//b', 'a/./b', 'a/../b'];
// O libcurl resolve /./ e /../ depois de o SDK assinar, e a assinatura deixa de conferir. Só vale como
// normalização do cliente se o mesmo envio passar com CURLOPT_PATH_AS_IS; senão é falha.
$literal = function (S3Client $sender, string $literalKey) use ($matrix, $source): void {
    $sender->putObject(['Bucket' => $source, 'Key' => $literalKey, 'Body' => $literalKey]);
    $matrix->same(in_array($literalKey, array_column($sender->listObjectsV2(['Bucket' => $source])['Contents'], 'Key'), true), true);
    foreach (['a/b', 'b', $literalKey] as $key) {
        $matrix->same((string) $sender->getObject(['Bucket' => $source, 'Key' => $key])['Body'], $key);
    }
};
$asIs = $connect(['http' => ['verify' => $certificate === '' ? true : $certificate, 'curl' => [CURLOPT_PATH_AS_IS => true]]]);
foreach ($literalKeys as $literalKey) {
    $operation = "chave {$literalKey}";
    try {
        $literal($client, $literalKey);
        $matrix->report($operation, 'passou', '');

        continue;
    } catch (Throwable $exception) {
        $isBadSignature = $exception instanceof AwsException && $exception->getAwsErrorCode() === 'SignatureDoesNotMatch';
        if (! $isBadSignature) {
            $matrix->failures++;
            $matrix->report($operation, 'falhou', $exception->getMessage());

            continue;
        }
    }
    try {
        $literal($asIs, $literalKey);
        $matrix->report($operation, 'normalizada pelo cliente', "o libcurl reescreve o caminho depois de assinado; passa com 'http' => ['curl' => [CURLOPT_PATH_AS_IS => true]]");
    } catch (Throwable $exception) {
        $matrix->failures++;
        $matrix->report($operation, 'falhou', $exception->getMessage());
    }
}

$put($source, 'digitos', '123456789');
$matrix->check('Range', function () use ($matrix, $content, $source): void {
    foreach (['bytes=1-3' => '234', 'bytes=7-' => '89', 'bytes=-2' => '89'] as $range => $expected) {
        $matrix->same($content($source, 'digitos', ['Range' => $range]), (string) $expected);
    }
});
$matrix->check('If-Match e If-None-Match no GET', function () use ($matrix, $client, $content, $source, $document, &$etag): void {
    $matrix->same($content($source, 'doc.txt', ['IfMatch' => $etag]), $document);
    $matrix->refusedWith(412, fn () => $client->getObject(['Bucket' => $source, 'Key' => 'doc.txt', 'IfMatch' => '"outro"']));
    $matrix->refusedWith(304, fn () => $client->getObject(['Bucket' => $source, 'Key' => 'doc.txt', 'IfNoneMatch' => $etag]));
});
$matrix->check('If-None-Match: * no PUT', function () use ($matrix, $client, $content, $source): void {
    $only = ['Bucket' => $source, 'Key' => 'unica', 'IfNoneMatch' => '*'];
    $client->putObject($only + ['Body' => 'primeiro']);
    $matrix->refused('PreconditionFailed', fn () => $client->putObject($only + ['Body' => 'segundo']));
    $matrix->same($content($source, 'unica'), 'primeiro');
});

$digits = [
    'CRC32' => 'y/Q5Jg==',
    'CRC32C' => '4waSgw==',
    'CRC64NVME' => 'rosUhgp5mIg=',
    'SHA1' => '98O8HYCOBHMq32eZZczDTKeuNEE=',
    'SHA256' => 'FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU=',
];
foreach ($digits as $algorithm => $sum) {
    // O SDK só calcula CRC32C e CRC64NVME com a extensão awscrt: sem ela, o valor vai pronto.
    $isSentReady = in_array($algorithm, ['CRC32C', 'CRC64NVME'], true) && ! extension_loaded('awscrt');
    $operation = 'checksum ' . strtolower($algorithm);
    $test = function () use ($matrix, $client, $source, $algorithm, $sum, $isSentReady): void {
        $object = ['Bucket' => $source, 'Key' => "checksum-{$algorithm}"];
        $declared = $isSentReady ? ["Checksum{$algorithm}" => $sum] : ['ChecksumAlgorithm' => $algorithm];
        $client->putObject($object + $declared + ['Body' => '123456789']);
        $answer = $client->getObject($object + ['ChecksumMode' => 'ENABLED']);
        $matrix->same((string) $answer['Body'], '123456789');
        $matrix->same($answer["Checksum{$algorithm}"], $sum);
    };
    if (! $isSentReady) {
        $matrix->check($operation, $test);

        continue;
    }
    try {
        $test();
        $matrix->report($operation, 'passou', 'valor enviado pronto: o SDK PHP só o calcula com a extensão awscrt');
    } catch (Throwable $exception) {
        $matrix->failures++;
        $matrix->report($operation, 'falhou', $exception->getMessage());
    }
}
$matrix->check('checksum errado é recusado', function () use ($matrix, $client, $source, $digits): void {
    $object = ['Bucket' => $source, 'Key' => 'recusado'];
    $matrix->refused('BadDigest', fn () => $client->putObject($object + ['Body' => '123456780', 'ChecksumSHA256' => $digits['SHA256']]));
    $matrix->refusedWith(404, fn () => $client->headObject($object));
});

$lists = 'matriz-lista';
$listed = ['p/1', 'p/2', 'p/3', 'q r/é+1', 'z'];
$client->createBucket(['Bucket' => $lists]);
foreach ($listed as $key) {
    $put($lists, $key, $key);
}
// keys percorre as páginas de duas em duas.
$keys = function (string $operation, string $field) use ($client, $lists): array {
    $found = [];
    foreach ($client->getPaginator($operation, ['Bucket' => $lists, 'MaxKeys' => 2]) as $page) {
        array_push($found, ...array_column($page[$field] ?? [], 'Key'));
    }

    return $found;
};
$matrix->check('ListObjectsV2', function () use ($matrix, $client, $keys, $lists, $listed): void {
    $matrix->same($keys('ListObjectsV2', 'Contents'), $listed);
    $grouped = $client->listObjectsV2(['Bucket' => $lists, 'Delimiter' => '/']);
    $matrix->same([count($grouped['CommonPrefixes']), count($grouped['Contents'])], [2, 1]);
});
$matrix->check('ListObjects', function () use ($matrix, $keys, $listed): void {
    $matrix->same($keys('ListObjects', 'Contents'), $listed);
});
$matrix->check('ListObjectVersions', function () use ($matrix, $keys, $listed): void {
    $matrix->same($keys('ListObjectVersions', 'Versions'), $listed);
});

$matrix->check('CopyObject', function () use ($matrix, $client, $content, $source, $target, $document): void {
    $origin = ['CopySource' => "{$source}/doc.txt"];
    $client->copyObject($origin + ['Bucket' => $target, 'Key' => 'copia']);
    $client->copyObject($origin + ['Bucket' => $target, 'Key' => 'trocada', 'MetadataDirective' => 'REPLACE', 'Metadata' => ['dono' => 'y']]);
    $matrix->same($client->headObject(['Bucket' => $target, 'Key' => 'copia'])['Metadata']['dono'], 'x');
    $matrix->same($client->headObject(['Bucket' => $target, 'Key' => 'trocada'])['Metadata']['dono'], 'y');
    $matrix->same($content($target, 'copia'), $document);
});

$versioned = 'matriz-versoes';
$client->createBucket(['Bucket' => $versioned]);
$matrix->check('PutBucketVersioning', function () use ($client, $versioned): void {
    $client->putBucketVersioning(['Bucket' => $versioned, 'VersioningConfiguration' => ['Status' => 'Enabled']]);
});
$matrix->check('GetBucketVersioning', function () use ($matrix, $client, $versioned): void {
    $matrix->same($client->getBucketVersioning(['Bucket' => $versioned])['Status'], 'Enabled');
});
$matrix->check('ciclo de versões e marcador de exclusão', function () use ($matrix, $client, $put, $content, $versioned): void {
    $first = $put($versioned, 'v', 'um')['VersionId'];
    $put($versioned, 'v', 'dois');
    $matrix->same($content($versioned, 'v', ['VersionId' => $first]), 'um');
    $object = ['Bucket' => $versioned, 'Key' => 'v'];
    $deleted = $client->deleteObject($object);
    $matrix->same($deleted['DeleteMarker'], true);
    $matrix->refused('NoSuchKey', fn () => $client->getObject($object));
    $all = $client->listObjectVersions(['Bucket' => $versioned]);
    $matrix->same([count($all['Versions']), count($all['DeleteMarkers'])], [2, 1]);
    $client->deleteObject($object + ['VersionId' => $deleted['VersionId']]);
    $client->deleteObject($object + ['VersionId' => $first]);
    $matrix->refused('NoSuchVersion', fn () => $client->getObject($object + ['VersionId' => $first]));
    $matrix->same($content($versioned, 'v'), 'dois');
});

$part = str_repeat('p', 5 << 20);
$partial = ['Bucket' => $target, 'Key' => 'em-partes'];
$parts = [];
$matrix->check('CreateMultipartUpload', function () use ($matrix, $client, &$partial): void {
    $partial['UploadId'] = $client->createMultipartUpload($partial)['UploadId'];
    $matrix->same($partial['UploadId'] !== '', true);
});
$matrix->check('UploadPart', function () use ($client, $part, &$partial, &$parts): void {
    $answer = $client->uploadPart($partial + ['PartNumber' => 1, 'Body' => $part]);
    $parts[] = array_filter(['PartNumber' => 1, 'ETag' => $answer['ETag'], 'ChecksumCRC32' => $answer['ChecksumCRC32']]);
});
$matrix->check('UploadPartCopy', function () use ($client, $source, &$partial, &$parts): void {
    $answer = $client->uploadPartCopy($partial + ['PartNumber' => 2, 'CopySource' => "{$source}/digitos", 'CopySourceRange' => 'bytes=0-3']);
    $parts[] = array_filter(['PartNumber' => 2, 'ETag' => $answer['CopyPartResult']['ETag'], 'ChecksumCRC32' => $answer['CopyPartResult']['ChecksumCRC32'] ?? null]);
});
$matrix->check('ListParts', function () use ($matrix, $client, &$partial): void {
    $matrix->same(array_map(intval(...), array_column($client->listParts($partial)['Parts'], 'Size')), [5 << 20, 4]);
});
$matrix->check('ListMultipartUploads', function () use ($matrix, $client, $target, &$partial): void {
    $matrix->same(array_column($client->listMultipartUploads(['Bucket' => $target])['Uploads'], 'UploadId'), [$partial['UploadId']]);
});
$matrix->check('CompleteMultipartUpload', function () use ($matrix, $client, $content, $target, $part, &$partial, &$parts): void {
    $answer = $client->completeMultipartUpload($partial + ['MultipartUpload' => ['Parts' => $parts]]);
    $matrix->same(str_ends_with($answer['ETag'], '-2"'), true);
    $matrix->same($content($target, 'em-partes') === $part . '1234', true);
});
$matrix->check('AbortMultipartUpload', function () use ($matrix, $client, $target): void {
    $aborted = ['Bucket' => $target, 'Key' => 'abortado'];
    $aborted['UploadId'] = $client->createMultipartUpload($aborted)['UploadId'];
    $client->abortMultipartUpload($aborted);
    $matrix->refused('NoSuchUpload', fn () => $client->listParts($aborted));
});
$matrix->check('envio de 64 MiB em partes pela ferramenta do cliente', function () use ($matrix, $client, $content, $target): void {
    $large = random_bytes(64 << 20);
    $stream = fopen('php://temp', 'r+');
    fwrite($stream, $large);
    rewind($stream);
    $uploaded = (new MultipartUploader($client, $stream, ['bucket' => $target, 'key' => 'grande']))->upload();
    $matrix->same(str_ends_with($uploaded['ETag'], '-13"'), true);
    $matrix->same($content($target, 'grande') === $large, true);
});

$signed = function (string $command, string $key) use ($client, $source): string {
    $request = $client->createPresignedRequest($client->getCommand($command, ['Bucket' => $source, 'Key' => $key]), '+10 minutes');

    return (string) $request->getUri();
};
$matrix->check('URL assinada de GET', function () use ($matrix, $signed, $document): void {
    $url = $signed('GetObject', 'doc.txt');
    $matrix->same($matrix->curl([$url]), ['200', $document]);
    $matrix->same($matrix->curl([str_replace('doc.txt', 'outro', $url)])[0], '403');
});
$matrix->check('URL assinada de PUT', function () use ($matrix, $signed, $content, $source): void {
    $sent = $matrix->curl(['--request', 'PUT', '--data-binary', 'enviado sem credencial', $signed('PutObject', 'assinado')]);
    $matrix->same($sent[0], '200');
    $matrix->same($content($source, 'assinado'), 'enviado sem credencial');
});
$matrix->check('URL assinada com //, /./ e /../', function () use ($matrix, $signed, $content, $source, $literalKeys): void {
    foreach ($literalKeys as $key) {
        $sent = $matrix->curl(['--request', 'PUT', '--data-binary', "assinado {$key}", $signed('PutObject', $key)]);
        $matrix->same($sent[0], '200');
        $matrix->same($matrix->curl([$signed('GetObject', $key)]), ['200', "assinado {$key}"]);
    }
    $matrix->same($content($source, 'b'), 'b');
});

$matrix->check('operação fora da v1 responde NotImplemented', function () use ($matrix, $client, $source): void {
    $matrix->refused('NotImplemented', fn () => $client->getBucketPolicy(['Bucket' => $source]));
});
$matrix->check('DeleteObject', function () use ($matrix, $client, $lists): void {
    $client->deleteObject(['Bucket' => $lists, 'Key' => 'z']);
    $matrix->refused('NoSuchKey', fn () => $client->getObject(['Bucket' => $lists, 'Key' => 'z']));
});
$matrix->check('DeleteObjects', function () use ($matrix, $client, $keysOf, $lists, $listed): void {
    $objects = array_map(fn (string $key): array => ['Key' => $key], array_slice($listed, 0, 4));
    $matrix->same(count($client->deleteObjects(['Bucket' => $lists, 'Delete' => ['Objects' => $objects]])['Deleted']), 4);
    $matrix->same($keysOf($lists), []);
});
$matrix->check('DeleteBucket', function () use ($matrix, $client, $source, $lists): void {
    $matrix->refused('BucketNotEmpty', fn () => $client->deleteBucket(['Bucket' => $source]));
    $client->deleteBucket(['Bucket' => $lists]);
});

$matrix->check('Flysystem (Laravel): gravar, ler, listar, copiar, mover e apagar', function () use ($matrix, $client, $target): void {
    $disk = new Filesystem(new AwsS3V3Adapter($client, $target, 'laravel'));
    $disk->write('pequeno.txt', 'pelo Laravel');
    $matrix->same($disk->read('pequeno.txt'), 'pelo Laravel');
    $large = random_bytes(20 << 20);
    $stream = fopen('php://temp', 'r+');
    fwrite($stream, $large);
    rewind($stream);
    $disk->writeStream('grande.bin', $stream);
    $matrix->same($disk->read('grande.bin') === $large, true);
    $matrix->same($disk->fileSize('grande.bin'), 20 << 20);
    $disk->copy('pequeno.txt', 'copia.txt');
    $disk->move('copia.txt', 'movido.txt');
    $matrix->same(count($disk->listContents('', true)->toArray()), 3);
    $matrix->same($disk->visibility('pequeno.txt'), 'private');
    [$status, $body] = $matrix->curl([$disk->temporaryUrl('movido.txt', new DateTimeImmutable('+10 minutes'))]);
    $matrix->same([$status, $body], ['200', 'pelo Laravel']);
    $disk->delete('movido.txt');
    $matrix->same($disk->fileExists('movido.txt'), false);
});

$matrix->check('estilo de endereço conferido nas requisições', function () use ($matrix, $style): void {
    // ListBuckets não tem bucket e vai para o nome base.
    $allowed = $style === 'path' ? '/^127\.0\.0\.1$/' : '/^([a-z0-9-]+\.)?localhost$/';
    $matrix->same(array_values(array_unique(preg_grep($allowed, $matrix->hosts, PREG_GREP_INVERT))), []);
    $matrix->same(count($matrix->hosts) > 50, true);
    $matrix->same($style === 'path' || preg_grep('/\.localhost$/', $matrix->hosts) !== [], true);
});

exit($matrix->failures === 0 ? 0 : 1);
