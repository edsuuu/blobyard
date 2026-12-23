// A v1 inteira pelo AWS SDK for JavaScript v3, uma linha de resultado por operação. Quem roda é
// compat/go/matriz_test.go.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import * as s3 from "@aws-sdk/client-s3";
import { Upload } from "@aws-sdk/lib-storage";
import { getSignedUrl } from "@aws-sdk/s3-request-presigner";

const { BLOBYARD_ENDPOINT: endpoint, BLOBYARD_STYLE: style, BLOBYARD_CA: certificate } = process.env;
const hosts = [];
let failures = 0;

// connect guarda o host de cada requisição: é o que prova o estilo de endereço usado.
function connect(options = {}) {
    const connected = new s3.S3Client({ endpoint, region: "us-east-1", forcePathStyle: style === "path", ...options });
    connected.middlewareStack.add(
        (next) => (args) => {
            hosts.push(args.request.hostname);
            return next(args);
        },
        { step: "finalizeRequest", name: "recordHost" },
    );
    return connected;
}

const client = connect();
const send = (command, input, sender = client) => sender.send(new s3[`${command}Command`](input));

function report(operation, status, detail) {
    console.log(["resultado", operation, status, String(detail).replace(/\s+/g, " ").slice(0, 600)].join("\t"));
}

async function check(operation, test) {
    try {
        await test();
        report(operation, "passou", "");
    } catch (error) {
        failures++;
        report(operation, "falhou", `${error.name}: ${error.message}`);
    }
}

async function refused(code, request) {
    await assert.rejects(request, (error) => {
        assert.equal(error.name, code);
        return true;
    });
}

async function refusedWith(status, request) {
    await assert.rejects(request, (error) => {
        assert.equal(error.$metadata?.httpStatusCode, status);
        return true;
    });
}

async function content(Bucket, Key, extra = {}) {
    const answer = await send("GetObject", { Bucket, Key, ...extra });
    return Buffer.from(await answer.Body.transformToByteArray());
}

const text = async (Bucket, Key, extra) => (await content(Bucket, Key, extra)).toString();
const put = (Bucket, Key, Body) => send("PutObject", { Bucket, Key, Body });
const keysOf = async (Bucket) => ((await send("ListObjectsV2", { Bucket })).Contents ?? []).map((object) => object.Key);

// curl usa --path-as-is: fetch e new URL resolvem /./ e /../ por conta própria.
function curl(...args) {
    const base = ["--silent", "--show-error", "--path-as-is", "--write-out", "\n%{http_code}"];
    if (certificate) {
        base.push("--cacert", certificate);
    }
    const output = execFileSync("curl", [...base, ...args]).toString();
    const position = output.lastIndexOf("\n");
    return { status: output.slice(position + 1), body: output.slice(0, position) };
}

const version = (name) => JSON.parse(readFileSync(new URL(`./node_modules/@aws-sdk/${name}/package.json`, import.meta.url))).version;
report("versão", "passou", `SDK for JavaScript v3, client-s3 ${version("client-s3")}, lib-storage ${version("lib-storage")}, Node ${process.versions.node}`);

const source = "matriz-origem";
const target = "matriz-destino";

await check("CreateBucket", async () => {
    await send("CreateBucket", { Bucket: source });
    await send("CreateBucket", { Bucket: target });
    await refused("BucketAlreadyOwnedByYou", send("CreateBucket", { Bucket: source }));
});
await check("HeadBucket", () => send("HeadBucket", { Bucket: source }));
await check("ListBuckets", async () => assert.equal((await send("ListBuckets", {})).Buckets.length, 2));
await check("GetBucketLocation", async () => assert.ok(!(await send("GetBucketLocation", { Bucket: source })).LocationConstraint));
await check("GetBucketAcl", async () => {
    const { Grants } = await send("GetBucketAcl", { Bucket: source });
    assert.deepEqual(Grants.map((grant) => grant.Permission), ["FULL_CONTROL"]);
});

const refusals = [
    ["segredo errado é recusado", "SignatureDoesNotMatch", { accessKeyId: process.env.AWS_ACCESS_KEY_ID, secretAccessKey: "outro-segredo-qualquer" }],
    ["chave desconhecida é recusada", "InvalidAccessKeyId", { accessKeyId: "NAOEXISTE", secretAccessKey: process.env.AWS_SECRET_ACCESS_KEY }],
];
for (const [operation, code, credentials] of refusals) {
    await check(operation, () => refused(code, send("ListObjectsV2", { Bucket: source }, connect({ credentials }))));
}

const document = "conteúdo do documento";
let etag;
await check("PutObject", async () => {
    const answer = await send("PutObject", {
        Bucket: source, Key: "doc.txt", Body: document, ContentType: "text/plain", CacheControl: "max-age=60",
        ContentDisposition: "inline", ContentLanguage: "pt-BR", Metadata: { dono: "x" },
    });
    etag = answer.ETag;
    assert.equal(etag.length, 34);
});
await check("HeadObject", async () => {
    assert.equal((await send("HeadObject", { Bucket: source, Key: "doc.txt" })).ContentLength, Buffer.byteLength(document));
});
await check("GetObject", async () => assert.equal(await text(source, "doc.txt"), document));
await check("metadados e cabeçalhos preservados", async () => {
    const head = await send("HeadObject", { Bucket: source, Key: "doc.txt" });
    assert.deepEqual(
        [head.ContentType, head.CacheControl, head.ContentDisposition, head.ContentLanguage, head.Metadata.dono],
        ["text/plain", "max-age=60", "inline", "pt-BR", "x"],
    );
});
await check("x-amz-acl aceito no PUT e GetObjectAcl privada", async () => {
    await send("PutObject", { Bucket: source, Key: "acl", Body: "x", ACL: "public-read" });
    const { Grants } = await send("GetObjectAcl", { Bucket: source, Key: "acl" });
    assert.deepEqual(Grants.map((grant) => grant.Grantee.Type), ["CanonicalUser"]);
});

await check("chave com espaço, acento, + e %", async () => {
    const key = "pasta/com espaço + é %41.bin";
    await put(source, key, "especial");
    assert.ok((await keysOf(source)).includes(key));
    assert.equal(await text(source, key), "especial");
});
await check("chave de 1024 bytes", async () => {
    const key = "é".repeat(512);
    await put(source, key, "longa");
    assert.equal(await text(source, key), "longa");
});
// a/b e b entram antes: uma chave normalizada cairia em cima deles.
await put(source, "a/b", "a/b");
await put(source, "b", "b");
const literalKeys = ["a//b", "a/./b", "a/../b"];
for (const literalKey of literalKeys) {
    await check(`chave ${literalKey}`, async () => {
        await put(source, literalKey, literalKey);
        assert.ok((await keysOf(source)).includes(literalKey));
        for (const key of ["a/b", "b", literalKey]) {
            assert.equal(await text(source, key), key);
        }
    });
}

await put(source, "digitos", "123456789");
await check("Range", async () => {
    for (const [range, expected] of [["bytes=1-3", "234"], ["bytes=7-", "89"], ["bytes=-2", "89"]]) {
        assert.equal(await text(source, "digitos", { Range: range }), expected);
    }
});
await check("If-Match e If-None-Match no GET", async () => {
    assert.equal(await text(source, "doc.txt", { IfMatch: etag }), document);
    await refusedWith(412, send("GetObject", { Bucket: source, Key: "doc.txt", IfMatch: '"outro"' }));
    await refusedWith(304, send("GetObject", { Bucket: source, Key: "doc.txt", IfNoneMatch: etag }));
});
await check("If-None-Match: * no PUT", async () => {
    await send("PutObject", { Bucket: source, Key: "unica", Body: "primeiro", IfNoneMatch: "*" });
    await refused("PreconditionFailed", send("PutObject", { Bucket: source, Key: "unica", Body: "segundo", IfNoneMatch: "*" }));
    assert.equal(await text(source, "unica"), "primeiro");
});

const digits = {
    CRC32: "y/Q5Jg==",
    CRC32C: "4waSgw==",
    CRC64NVME: "rosUhgp5mIg=",
    SHA1: "98O8HYCOBHMq32eZZczDTKeuNEE=",
    SHA256: "FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU=",
};
for (const [algorithm, sum] of Object.entries(digits)) {
    await check(`checksum ${algorithm.toLowerCase()}`, async () => {
        const Key = `checksum-${algorithm}`;
        await send("PutObject", { Bucket: source, Key, Body: "123456789", ChecksumAlgorithm: algorithm });
        const answer = await send("GetObject", { Bucket: source, Key, ChecksumMode: "ENABLED" });
        assert.equal(Buffer.from(await answer.Body.transformToByteArray()).toString(), "123456789");
        assert.equal(answer[`Checksum${algorithm}`], sum);
    });
}
await check("checksum errado é recusado", async () => {
    await refused("BadDigest", send("PutObject", { Bucket: source, Key: "recusado", Body: "123456780", ChecksumSHA256: digits.SHA256 }));
    await refusedWith(404, send("HeadObject", { Bucket: source, Key: "recusado" }));
});

const lists = "matriz-lista";
const listed = ["p/1", "p/2", "p/3", "q r/é+1", "z"];
await send("CreateBucket", { Bucket: lists });
for (const key of listed) {
    await put(lists, key, key);
}
await check("ListObjectsV2", async () => {
    const keys = [];
    for await (const page of s3.paginateListObjectsV2({ client, pageSize: 2 }, { Bucket: lists })) {
        keys.push(...page.Contents.map((object) => object.Key));
    }
    assert.deepEqual(keys, listed);
    const grouped = await send("ListObjectsV2", { Bucket: lists, Delimiter: "/" });
    assert.deepEqual([grouped.CommonPrefixes.length, grouped.Contents.length], [2, 1]);
});
await check("ListObjects", async () => {
    const keys = [];
    let page;
    do {
        page = await send("ListObjects", { Bucket: lists, MaxKeys: 2, Marker: keys.at(-1) });
        keys.push(...page.Contents.map((object) => object.Key));
    } while (page.IsTruncated && keys.length < listed.length);
    assert.deepEqual(keys, listed);
});
await check("ListObjectVersions", async () => {
    const keys = [];
    let page = {};
    do {
        page = await send("ListObjectVersions", { Bucket: lists, MaxKeys: 2, KeyMarker: page.NextKeyMarker, VersionIdMarker: page.NextVersionIdMarker });
        keys.push(...page.Versions.map((entry) => entry.Key));
    } while (page.IsTruncated && keys.length < listed.length);
    assert.deepEqual(keys, listed);
});

await check("CopyObject", async () => {
    const CopySource = `${source}/doc.txt`;
    await send("CopyObject", { Bucket: target, Key: "copia", CopySource });
    await send("CopyObject", { Bucket: target, Key: "trocada", CopySource, MetadataDirective: "REPLACE", Metadata: { dono: "y" } });
    assert.equal((await send("HeadObject", { Bucket: target, Key: "copia" })).Metadata.dono, "x");
    assert.equal((await send("HeadObject", { Bucket: target, Key: "trocada" })).Metadata.dono, "y");
    assert.equal(await text(target, "copia"), document);
});

const versioned = "matriz-versoes";
await send("CreateBucket", { Bucket: versioned });
await check("PutBucketVersioning", () => send("PutBucketVersioning", { Bucket: versioned, VersioningConfiguration: { Status: "Enabled" } }));
await check("GetBucketVersioning", async () => assert.equal((await send("GetBucketVersioning", { Bucket: versioned })).Status, "Enabled"));
await check("ciclo de versões e marcador de exclusão", async () => {
    const first = (await put(versioned, "v", "um")).VersionId;
    await put(versioned, "v", "dois");
    assert.equal(await text(versioned, "v", { VersionId: first }), "um");
    const deleted = await send("DeleteObject", { Bucket: versioned, Key: "v" });
    assert.equal(deleted.DeleteMarker, true);
    await refused("NoSuchKey", send("GetObject", { Bucket: versioned, Key: "v" }));
    const all = await send("ListObjectVersions", { Bucket: versioned });
    assert.deepEqual([all.Versions.length, all.DeleteMarkers.length], [2, 1]);
    await send("DeleteObject", { Bucket: versioned, Key: "v", VersionId: deleted.VersionId });
    await send("DeleteObject", { Bucket: versioned, Key: "v", VersionId: first });
    await refused("NoSuchVersion", send("GetObject", { Bucket: versioned, Key: "v", VersionId: first }));
    assert.equal(await text(versioned, "v"), "dois");
});

const part = Buffer.alloc(5 << 20, "p");
const partial = { Bucket: target, Key: "em-partes" };
const parts = [];
await check("CreateMultipartUpload", async () => {
    partial.UploadId = (await send("CreateMultipartUpload", { ...partial })).UploadId;
    assert.ok(partial.UploadId);
});
await check("UploadPart", async () => {
    const answer = await send("UploadPart", { ...partial, PartNumber: 1, Body: part });
    parts.push({ PartNumber: 1, ETag: answer.ETag, ChecksumCRC32: answer.ChecksumCRC32 });
});
await check("UploadPartCopy", async () => {
    const answer = await send("UploadPartCopy", { ...partial, PartNumber: 2, CopySource: `${source}/digitos`, CopySourceRange: "bytes=0-3" });
    parts.push({ PartNumber: 2, ETag: answer.CopyPartResult.ETag, ChecksumCRC32: answer.CopyPartResult.ChecksumCRC32 });
});
await check("ListParts", async () => {
    assert.deepEqual((await send("ListParts", partial)).Parts.map((entry) => entry.Size), [5 << 20, 4]);
});
await check("ListMultipartUploads", async () => {
    const { Uploads } = await send("ListMultipartUploads", { Bucket: target });
    assert.deepEqual(Uploads.map((upload) => upload.UploadId), [partial.UploadId]);
});
await check("CompleteMultipartUpload", async () => {
    const answer = await send("CompleteMultipartUpload", { ...partial, MultipartUpload: { Parts: parts } });
    assert.match(answer.ETag, /-2"$/);
    assert.ok((await content(target, "em-partes")).equals(Buffer.concat([part, Buffer.from("1234")])));
});
await check("AbortMultipartUpload", async () => {
    const aborted = { Bucket: target, Key: "abortado" };
    aborted.UploadId = (await send("CreateMultipartUpload", { ...aborted })).UploadId;
    await send("AbortMultipartUpload", aborted);
    await refused("NoSuchUpload", send("ListParts", aborted));
});
await check("envio de 64 MiB em partes pela ferramenta do cliente", async () => {
    const large = randomBytes(64 << 20);
    const uploaded = await new Upload({ client, params: { Bucket: target, Key: "grande", Body: large } }).done();
    assert.match(uploaded.ETag, /-13"$/);
    assert.ok((await content(target, "grande")).equals(large));
});

const signedGet = (Key) => getSignedUrl(client, new s3.GetObjectCommand({ Bucket: source, Key }), { expiresIn: 600 });
const signedPut = (Key) => getSignedUrl(client, new s3.PutObjectCommand({ Bucket: source, Key }), { expiresIn: 600 });
await check("URL assinada de GET", async () => {
    const url = await signedGet("doc.txt");
    const answer = await fetch(url);
    assert.equal(answer.status, 200);
    assert.equal(await answer.text(), document);
    assert.equal((await fetch(url.replace("doc.txt", "outro"))).status, 403);
});
await check("URL assinada de PUT", async () => {
    const answer = await fetch(await signedPut("assinado"), { method: "PUT", body: "enviado sem credencial" });
    assert.equal(answer.status, 200, await answer.text());
    assert.equal(await text(source, "assinado"), "enviado sem credencial");
});
await check("URL assinada com //, /./ e /../", async () => {
    for (const key of literalKeys) {
        const sent = curl("--request", "PUT", "--data-binary", `assinado ${key}`, await signedPut(key));
        assert.equal(sent.status, "200", `${key}: ${sent.body}`);
        assert.deepEqual(curl(await signedGet(key)), { status: "200", body: `assinado ${key}` });
    }
    assert.equal(await text(source, "b"), "b");
});

await check("operação fora da v1 responde NotImplemented", () => refused("NotImplemented", send("GetBucketPolicy", { Bucket: source })));
await check("DeleteObject", async () => {
    await send("DeleteObject", { Bucket: lists, Key: "z" });
    await refused("NoSuchKey", send("GetObject", { Bucket: lists, Key: "z" }));
});
await check("DeleteObjects", async () => {
    const Objects = listed.slice(0, 4).map((Key) => ({ Key }));
    const { Deleted } = await send("DeleteObjects", { Bucket: lists, Delete: { Objects } });
    assert.equal(Deleted.length, 4);
    assert.deepEqual(await keysOf(lists), []);
});
await check("DeleteBucket", async () => {
    await refused("BucketNotEmpty", send("DeleteBucket", { Bucket: source }));
    await send("DeleteBucket", { Bucket: lists });
});

await check("estilo de endereço conferido nas requisições", async () => {
    // ListBuckets não tem bucket e vai para o nome base.
    const allowed = style === "path" ? /^127\.0\.0\.1$/ : /^([a-z0-9-]+\.)?localhost$/;
    assert.deepEqual(hosts.filter((host) => !allowed.test(host)), []);
    assert.ok(hosts.length > 50);
    assert.ok(style === "path" || hosts.some((host) => host.endsWith(".localhost")));
});

client.destroy();
process.exitCode = failures ? 1 : 0;
