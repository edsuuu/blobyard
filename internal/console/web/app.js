import { Api } from './api.js';
import { BucketsView } from './buckets-view.js';
import { Dialog } from './dialog.js';
import { Gauge } from './gauge.js';
import { HealthView } from './health-view.js';
import { KeysView } from './keys-view.js';
import { LoginView } from './login-view.js';
import { ObjectsView } from './objects-view.js';
import { Ui } from './ui.js';

class App {
  api = new Api();
  dialog = new Dialog(document.getElementById('dialog'));
  root = document.getElementById('root');
  session = null;
  visit = 0;

  async start() {
    this.api.onExpired = () => this.signOut('Sessão encerrada. Entre de novo.');
    window.addEventListener('hashchange', () => this.navigate());
    try {
      const session = await this.api.call('GET', '/api/session');
      if (!session) {
        this.signOut('');
        return;
      }
      this.signIn(session);
    } catch (error) {
      this.signOut(error.message);
    }
  }

  signIn(session) {
    this.session = session;
    this.api.csrf = session.csrf;
    this.content = Ui.element('main', { id: 'content', tabindex: '-1' });
    this.meter = Ui.element('a', { class: 'meter', href: '#/health' });
    this.links = [['#/', 'bucket', 'Buckets'], ['#/keys', 'key', 'Chaves'], ['#/health', 'health', 'Saúde']]
      .map(([href, icon, label]) => Ui.element('a', { href }, Ui.icon(icon), label));
    this.root.replaceChildren(
      Ui.element('a', { class: 'skip', href: '#content', onclick: (event) => this.skip(event) }, 'Pular para o conteúdo'),
      Ui.element('div', { class: 'shell' },
        Ui.element('header', { class: 'rail ground' },
          Ui.element('a', { class: 'brand', href: '#/' }, Ui.element('img', { src: 'favicon.svg', alt: '', width: 28, height: 28 }), 'blobyard'),
          Ui.element('nav', { 'aria-label': 'Seções' }, this.links),
          Ui.element('div', { class: 'rail-foot' },
            this.meter,
            Ui.element('span', { class: 'mono suave' }, session.accessKey),
            Ui.button('Sair', { icon: 'exit', onclick: () => this.leave() }))),
        this.content));
    this.navigate();
  }

  signOut(message) {
    this.session = null;
    this.visit++;
    this.api.csrf = 'login';
    if (this.dialog.node.open) {
      this.dialog.close();
    }
    new LoginView(this).show(this.root, message);
  }

  async leave() {
    try {
      await this.api.call('DELETE', '/api/session');
    } catch (error) {
      // 401 é a sessão que já acabou; em qualquer outro erro ela segue aberta no servidor.
      if (error.status !== 401) {
        this.toast(`Você ainda não saiu. ${error.message}`);
        return;
      }
    }
    location.hash = '';
    this.signOut('');
  }

  skip(event) {
    event.preventDefault();
    this.content.focus();
  }

  view() {
    const [path, query] = location.hash.slice(1).split('?');
    const [, section = '', name = ''] = path.split('/');
    if (section === 'b') {
      return { current: 0, screen: new ObjectsView(this, decodeURIComponent(name), new URLSearchParams(query)) };
    }
    if (section === 'keys') {
      return { current: 1, screen: new KeysView(this) };
    }
    if (section === 'health') {
      return { current: 2, screen: new HealthView(this) };
    }
    return { current: 0, screen: new BucketsView(this) };
  }

  async navigate() {
    if (!this.session) {
      return;
    }
    if (this.dialog.node.open) {
      this.dialog.close();
    }
    const { current, screen } = this.view();
    this.screen = screen;
    this.links.forEach((link, position) => (position === current ? link.setAttribute('aria-current', 'page') : link.removeAttribute('aria-current')));
    this.content.replaceChildren(Ui.element('div', { class: 'sheet loading', 'aria-busy': 'true', 'aria-label': 'Carregando' }, [1, 2, 3, 4].map(() => Ui.element('span'))));
    await this.render();
    this.content.querySelector('h1')?.focus();
  }

  async refresh(focus) {
    await this.render();
    const wanted = focus && this.content.querySelector(`[data-focus="${CSS.escape(focus)}"]`);
    (wanted || this.content.querySelector('h1'))?.focus();
  }

  async render() {
    const visit = ++this.visit;
    let nodes;
    try {
      nodes = await this.screen.render();
    } catch (error) {
      nodes = [
        Ui.element('h1', { tabindex: '-1' }, 'Não deu para carregar'),
        Ui.element('div', { class: 'notice bad', role: 'alert' }, Ui.element('p', {}, error.message)),
        Ui.button('Tentar de novo', { class: 'primary', onclick: () => this.navigate() }),
      ];
    }
    if (visit !== this.visit || !this.session) {
      return;
    }
    this.content.replaceChildren(...nodes.filter(Boolean));
    document.title = `${this.content.querySelector('h1')?.textContent ?? 'Console'} · blobyard`;
    this.measure();
  }

  async measure() {
    const health = await this.api.call('GET', '/api/health').catch(() => null);
    if (!health || !this.session) {
      return;
    }
    this.meter.replaceChildren(
      Gauge.draw(health),
      Ui.element('span', {}, Ui.element('strong', {}, `${Ui.bytes(health.free)} livres`), health.writesSuspended ? 'Escrita suspensa' : `de ${Ui.bytes(health.total)}`));
    const problems = health.corrupted.length + (health.writesSuspended ? 1 : 0);
    this.links[2].querySelector('.count')?.remove();
    if (problems) {
      this.links[2].append(Ui.element('span', { class: 'count', title: 'Problemas na saúde' }, problems));
    }
  }

  async attempt(action, success, focus) {
    try {
      await action();
    } catch (error) {
      this.toast(error.message);
      return;
    }
    this.toast(success);
    await this.refresh(focus);
  }

  toast(message) {
    const toast = Ui.element('div', { class: 'toast' }, message);
    document.getElementById('toasts').replaceChildren(toast);
    setTimeout(() => toast.remove(), 6000);
  }
}

new App().start();
