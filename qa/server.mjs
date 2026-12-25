// O que o teste do console e a gravação usam para falar com um blobyard de verdade, com dados fictícios.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createHash, createHmac } from 'node:crypto';
import { once } from 'node:events';
import { sleep } from './cdp.mjs';

export const accessKey = 'BLOBYARDTESTE';
export const secretKey = 'blobyard-teste-segredo';
export const firstPort = Number(process.env.QA_PORT ?? 4160);

// startServer usa o primeiro par de portas livre de 4160 a 4168, ou a partir de QA_PORT.
export async function startServer(binary, data, options = []) {
  for (let port = firstPort; port < firstPort + 8; port++) {
    const child = spawn(binary, ['serve', '--data', data, '--listen', `127.0.0.1:${port}`, '--console', `127.0.0.1:${port + 1}`, ...options], {
      env: { ...process.env, BLOBYARD_ROOT_ACCESS_KEY: accessKey, BLOBYARD_ROOT_SECRET_KEY: secretKey },
      stdio: ['ignore', 'ignore', 'pipe'],
    });
    const server = { child, api: `http://127.0.0.1:${port}`, console: `http://127.0.0.1:${port + 1}`, log: '' };
    child.stderr.on('data', (chunk) => (server.log += chunk));
    while (child.exitCode === null && !server.log.includes('"msg":"api s3 no ar"')) {
      await sleep(50);
    }
    if (child.exitCode === null) {
      return server;
    }
    assert.match(server.log, /address already in use/, server.log);
  }
  throw new Error(`nenhuma porta livre de ${firstPort} a ${firstPort + 8}`);
}

export async function stopServer(server) {
  if (server && server.child.exitCode === null && server.child.signalCode === null) {
    const exited = once(server.child, 'exit');
    server.child.kill();
    await exited;
  }
}

// apiSession abre uma sessão por fora da tela, para preparar e conferir o que os testes precisam.
export async function apiSession(server) {
  const login = await fetch(`${server.console}/api/session`, { method: 'POST', headers: { 'X-Blobyard-CSRF': 'login' }, body: JSON.stringify({ accessKey, secretKey }) });
  const { csrf } = await login.json();
  const headers = { 'X-Blobyard-CSRF': csrf, cookie: login.headers.get('set-cookie').split(';')[0] };
  const call = async (method, path, body) => {
    const response = await fetch(server.console + path, { method, headers, body });
    assert.ok(response.ok, `${method} ${path}: ${response.status} ${await response.clone().text()}`);
    return response;
  };
  const put = (bucket, key, content) => call('PUT', `/api/buckets/${bucket}/object?key=${encodeURIComponent(key)}`, content);
  const read = async (bucket, key) => (await call('GET', `/api/buckets/${bucket}/download?key=${encodeURIComponent(key)}`)).text();
  return { call, put, read, cookie: headers.cookie };
}

// signed faz o mínimo de SigV4 para o envio em partes, que o console não cria. A query vem em ordem.
export async function signed(api, method, path, query, body = '') {
  const host = new URL(api).host;
  const stamp = new Date().toISOString().replace(/[-:]|\.\d+/g, '');
  const scope = `${stamp.slice(0, 8)}/us-east-1/s3/aws4_request`;
  const hash = (content) => createHash('sha256').update(content).digest('hex');
  const canonical = [method, path, query, `host:${host}`, `x-amz-content-sha256:${hash(body)}`, `x-amz-date:${stamp}`, '', 'host;x-amz-content-sha256;x-amz-date', hash(body)].join('\n');
  const signingKey = scope.split('/').reduce((secret, part) => createHmac('sha256', secret).update(part).digest(), `AWS4${secretKey}`);
  const signature = createHmac('sha256', signingKey).update(['AWS4-HMAC-SHA256', stamp, scope, hash(canonical)].join('\n')).digest('hex');
  const response = await fetch(`${api}${path}?${query}`, {
    method,
    body: body.length ? body : undefined,
    headers: {
      'x-amz-date': stamp,
      'x-amz-content-sha256': hash(body),
      authorization: `AWS4-HMAC-SHA256 Credential=${accessKey}/${scope}, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=${signature}`,
    },
  });
  const text = await response.text();
  assert.equal(response.status, 200, text);
  return text;
}

// startMultipart abre um envio em partes, manda as que receber e o deixa pela metade.
export async function startMultipart(api, bucket, key, parts = []) {
  const path = `/${bucket}/${key}`;
  const [, uploadId] = (await signed(api, 'POST', path, 'uploads=')).match(/<UploadId>([^<]+)</);
  for (const [position, part] of parts.entries()) {
    await signed(api, 'PUT', path, `partNumber=${position + 1}&uploadId=${encodeURIComponent(uploadId)}`, part);
  }
  return uploadId;
}
