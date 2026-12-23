// Primeiro contato do AWS SDK for JavaScript v3 com o blobyard. Quem roda é compat/go/fumaca_test.go.
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { CreateBucketCommand, GetObjectCommand, HeadObjectCommand, PutObjectCommand, S3Client } from "@aws-sdk/client-s3";
import { getSignedUrl } from "@aws-sdk/s3-request-presigner";

const client = new S3Client({ endpoint: process.env.BLOBYARD_ENDPOINT, region: "us-east-1", forcePathStyle: true });
const Bucket = "fumaca-js";
const content = randomBytes(300_000);

await client.send(new CreateBucketCommand({ Bucket }));

const Key = "pasta/com espaço + é.bin";
await client.send(new PutObjectCommand({ Bucket, Key, Body: content, ContentEncoding: "gzip", Metadata: { dono: "x" } }));
const received = await client.send(new GetObjectCommand({ Bucket, Key }));
assert.deepEqual(Buffer.from(await received.Body.transformToByteArray()), content);
assert.equal(received.ContentEncoding, "gzip");
assert.deepEqual(received.Metadata, { dono: "x" });

// A URL traz na query o checksum de um corpo vazio; o blobyard não pode conferir o corpo contra ele.
const putURL = await getSignedUrl(client, new PutObjectCommand({ Bucket, Key: "assinada" }), { expiresIn: 60 });
assert.match(putURL, /x-amz-checksum-crc32=AAAAAA%3D%3D/);
const sent = await fetch(putURL, { method: "PUT", body: content });
assert.equal(sent.status, 200, await sent.text());

const getURL = await getSignedUrl(client, new GetObjectCommand({ Bucket, Key: "assinada" }), { expiresIn: 60 });
const answer = await fetch(getURL);
assert.equal(answer.status, 200);
assert.deepEqual(Buffer.from(await answer.arrayBuffer()), content);

const adulterated = await fetch(getURL.replace("assinada", "outra"));
assert.equal(adulterated.status, 403);
assert.match(await adulterated.text(), /SignatureDoesNotMatch/);

// Metadado em URL assinada só vale como cabeçalho; na query, o blobyard recusa em vez de perder.
const described = new PutObjectCommand({ Bucket, Key: "descrita", Metadata: { dono: "x" } });
const hoisted = await fetch(await getSignedUrl(client, described), { method: "PUT", body: content });
assert.equal(hoisted.status, 501);
const headerURL = await getSignedUrl(client, described, { unhoistableHeaders: new Set(["x-amz-meta-dono"]) });
const withHeader = await fetch(headerURL, { method: "PUT", body: content, headers: { "x-amz-meta-dono": "x" } });
assert.equal(withHeader.status, 200, await withHeader.text());
assert.deepEqual((await client.send(new HeadObjectCommand({ Bucket, Key: "descrita" }))).Metadata, { dono: "x" });

const head = await client.send(new HeadObjectCommand({ Bucket, Key: "assinada" }));
assert.equal(head.ContentLength, content.length);
console.log("fumaca.mjs: passou");
