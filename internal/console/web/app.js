import { Api } from './api.js';
import { BucketsView } from './buckets-view.js';
import { Dialog } from './dialog.js';
import { HealthView } from './health-view.js';
import { KeysView } from './keys-view.js';
import { LoginView } from './login-view.js';
import { ObjectsView } from './objects-view.js';
import { Ui } from './ui.js';

class App {
  api = new Api();
  dialog = new Dialog(document.getElementById('dialog'));
  drawer = new Dialog(document.getElementById('drawer'));
  root = document.getElementById('root');
  session = null;
  visit = 0;

  async start() {
    this.api.onExpired = () => this.signOut('Sessão encerrada. Entre de novo.');
    window.addEventListener('hashchange', () => this.navigate());
    ['scroll', 'resize'].forEach((event) => window.addEventListener(event, () => this.follow(), { passive: true }));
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
    this.content = Ui.element('main', { id: 'content', tabindex: '-1', 'aria-labelledby': 'title' });
    this.trail = Ui.element('ol', { class: 'crumbs' });
    this.links = [['#/keys', 'key', 'Chaves'], ['#/health', 'health', 'Saúde']]
      .map(([href, icon, label]) => Ui.element('a', { href }, Ui.icon(icon), label));
    this.street = Ui.element('header', { class: 'street road' },
      Ui.element('img', { src: 'favicon.svg', alt: 'blobyard', width: 28, height: 28 }),
      Ui.element('nav', { class: 'path', 'aria-label': 'Caminho' }, this.trail),
      Ui.element('nav', { class: 'sections', 'aria-label': 'Seções' }, this.links),
      Ui.element('div', { class: 'who' },
        Ui.element('span', { class: 'mono' }, session.accessKey),
        Ui.button('Sair', { icon: 'exit', onclick: () => this.leave() })));
    this.shell = Ui.element('div', { class: 'shell' }, this.street, this.content);
    this.root.replaceChildren(
      Ui.element('a', { class: 'skip', href: '#content', onclick: (event) => this.skip(event) }, 'Pular para o conteúdo'),
      this.shell);
    this.navigate();
  }

  signOut(message) {
    this.session = null;
    this.visit++;
    this.api.csrf = 'login';
    this.closeDialogs();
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

  closeDialogs() {
    [this.dialog, this.drawer].filter(({ node }) => node.open).forEach((dialog) => dialog.close());
  }

  view() {
    const [path, query] = location.hash.slice(1).split('?');
    const [, section = '', name = ''] = path.split('/');
    if (section === 'b') {
      return new ObjectsView(this, decodeURIComponent(name), new URLSearchParams(query));
    }
    if (section === 'keys') {
      return new KeysView(this);
    }
    if (section === 'health') {
      return new HealthView(this);
    }
    return new BucketsView(this);
  }

  // O caminho no alto é o título da tela e o jeito de voltar: o último trecho é o h1, os outros são links.
  showPath() {
    const steps = [['Pátio', '#/'], ...this.screen.path];
    this.trail.replaceChildren(...steps.map(([label, href], position) => Ui.element('li', {},
      position === steps.length - 1 ? Ui.element('h1', { id: 'title' }, label) : Ui.element('a', { href }, label))));
    const [, section] = location.hash.split(/[/?]/);
    this.links.forEach((link) => (link.hash === `#/${section}` ? link.setAttribute('aria-current', 'page') : link.removeAttribute('aria-current')));
    document.title = `${steps.at(-1)[0]} · blobyard`;
  }

  async navigate() {
    if (!this.session) {
      return;
    }
    this.closeDialogs();
    this.screen = this.view();
    this.showPath();
    this.setYard(this.screen.yard);
    this.content.replaceChildren(Ui.element('div', { class: 'sheet loading', 'aria-busy': 'true', 'aria-label': 'Carregando' }, [1, 2, 3, 4].map(() => Ui.element('span'))));
    scrollTo(0, 0);
    await this.render();
    this.content.focus({ preventScroll: true });
  }

  async refresh(focus) {
    await this.render();
    const wanted = focus && this.content.querySelector(`[data-focus="${CSS.escape(focus)}"]`);
    (wanted || this.content).focus({ preventScroll: !wanted });
  }

  async render() {
    const visit = ++this.visit;
    let nodes;
    let yard;
    try {
      nodes = await this.screen.render();
      yard = this.screen.yard;
    } catch (error) {
      nodes = [
        Ui.element('div', { class: 'failure' },
          Ui.element('h2', {}, 'Não deu para carregar'),
          Ui.element('div', { class: 'notice bad', role: 'alert' }, Ui.element('p', {}, error.message)),
          Ui.button('Tentar de novo', { class: 'primary', onclick: () => this.navigate() })),
      ];
    }
    if (visit !== this.visit || !this.session) {
      return;
    }
    this.content.replaceChildren(...nodes.filter(Boolean));
    this.setYard(yard);
    this.follow();
    this.measure();
  }

  setYard(yard) {
    this.yard?.node.remove();
    this.yard = yard;
    if (yard) {
      this.shell.append(yard.node);
    }
  }

  // follow diz ao CSS quanto da rua está à vista e põe a moldura do pátio no trecho da tabela que aparece.
  follow() {
    if (!this.session) {
      return;
    }
    const bar = Math.max(this.street.getBoundingClientRect().bottom, 0);
    document.documentElement.style.setProperty('--bar', `${bar}px`);
    this.yard?.follow(bar);
  }

  async measure() {
    const health = await this.api.call('GET', '/api/health').catch(() => null);
    if (!health || !this.session) {
      return;
    }
    this.yard?.showSpace(health);
    const link = this.links[1];
    const problems = health.corrupted.length + (health.writesSuspended ? 1 : 0);
    link.querySelector('.count')?.remove();
    if (problems) {
      link.append(Ui.element('span', { class: 'count', title: 'Problemas na saúde' }, problems));
    }
  }

  async attempt(action, success, focus) {
    try {
      await action();
    } catch (error) {
      this.toast(error.message);
      return;
    }
    this.closeDialogs();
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
