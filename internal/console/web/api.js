const offline = 'Não foi possível falar com o blobyard. Confira se o servidor está no ar.';

export class Api {
  csrf = 'login';
  onExpired = () => {};

  static url(path, query = {}) {
    const parameters = new URLSearchParams(Object.entries(query).filter(([, value]) => value));
    return parameters.size ? `${path}?${parameters}` : path;
  }

  async call(method, path, { query, body } = {}) {
    let response;
    try {
      response = await fetch(Api.url(path, query), {
        method,
        headers: { 'X-Blobyard-CSRF': this.csrf },
        body: body && JSON.stringify(body),
      });
    } catch {
      throw new Error(offline);
    }
    const text = await response.text();
    if (!response.ok) {
      throw this.failure(response.status, path, text);
    }
    return text ? JSON.parse(text) : null;
  }

  upload(path, query, file, { onProgress, signal }) {
    return new Promise((resolve, reject) => {
      const request = new XMLHttpRequest();
      request.open('PUT', Api.url(path, query));
      request.setRequestHeader('X-Blobyard-CSRF', this.csrf);
      request.setRequestHeader('Content-Type', file.type || 'binary/octet-stream');
      request.upload.addEventListener('progress', (event) => onProgress(event.loaded));
      request.addEventListener('load', () => (request.status < 300 ? resolve() : reject(this.failure(request.status, path, request.responseText))));
      request.addEventListener('error', () => reject(new Error(offline)));
      request.addEventListener('abort', () => reject(new Error('Envio cancelado.')));
      signal.addEventListener('abort', () => request.abort());
      request.send(file);
    });
  }

  failure(status, path, text) {
    let message = `O blobyard respondeu ${status}.`;
    try {
      message = JSON.parse(text).error;
    } catch {
      message = `O blobyard respondeu ${status}.`;
    }
    if (status === 401 && path !== '/api/session') {
      this.onExpired();
    }
    return Object.assign(new Error(message), { status });
  }
}
