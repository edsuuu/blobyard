// Chrome sem interface pelo protocolo de depuração, só com o que o Node já traz.
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { once } from 'node:events';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const chromePath = process.env.CHROME ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
export const temporaryFolder = () => mkdtempSync(join(process.platform === 'darwin' ? '/private/tmp' : tmpdir(), 'blobyard-'));
export const sleep = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

export class Browser {
  static async launch({ port = Number(process.env.QA_PORT ?? 4160) + 9 } = {}) {
    const profile = temporaryFolder();
    const chrome = spawn(chromePath, [
      '--headless=new', `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`,
      '--no-first-run', '--no-default-browser-check', '--disable-gpu', '--hide-scrollbars', 'about:blank',
    ], { stdio: 'ignore' });
    const browser = new Browser(chrome, profile);
    try {
      await browser.connect(port);
    } catch (error) {
      await browser.close();
      throw error;
    }
    return browser;
  }

  constructor(chrome, profile) {
    this.chrome = chrome;
    this.profile = profile;
    this.pending = new Map();
    this.listeners = new Map();
    this.nextID = 0;
  }

  async connect(port) {
    let target;
    for (let attempt = 0; attempt < 100 && !target; attempt++) {
      await sleep(100);
      target = await fetch(`http://127.0.0.1:${port}/json/list`)
        .then((response) => response.json())
        .then((targets) => targets.find((each) => each.type === 'page'))
        .catch(() => undefined);
    }
    if (!target) {
      throw new Error(`o Chrome não abriu a depuração na porta ${port}`);
    }
    this.socket = new WebSocket(target.webSocketDebuggerUrl);
    await once(this.socket, 'open');
    this.socket.addEventListener('message', ({ data }) => this.receive(JSON.parse(data)));
  }

  receive({ id, method, params, result, error }) {
    if (!id) {
      for (const listener of this.listeners.get(method) ?? []) {
        listener(params);
      }
      return;
    }
    const { resolve, reject } = this.pending.get(id);
    this.pending.delete(id);
    if (error) {
      reject(new Error(error.message));
      return;
    }
    resolve(result);
  }

  on(method, listener) {
    this.listeners.set(method, [...(this.listeners.get(method) ?? []), listener]);
  }

  send(method, params = {}) {
    const id = ++this.nextID;
    this.socket.send(JSON.stringify({ id, method, params }));
    return new Promise((resolve, reject) => this.pending.set(id, { resolve, reject }));
  }

  async evaluate(expression) {
    const { result, exceptionDetails } = await this.send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (exceptionDetails) {
      throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
    }
    return result.value;
  }

  async close() {
    this.socket?.close();
    if (this.chrome.exitCode === null && this.chrome.signalCode === null) {
      const exited = once(this.chrome, 'exit');
      this.chrome.kill();
      await exited;
    }
    rmSync(this.profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
}
