// Abre cada tela do console e cada página em 6 larguras, 2 temas, com e sem movimento reduzido.
// PRINTS=<pasta> grava os prints, só no Chromium. SITE_URL=<endereço> confere a página publicada.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import { deepFolder, longBucket, longName } from './setup.mjs';

const sizes = [[320, 568], [375, 812], [768, 1024], [1024, 768], [1440, 900], [1920, 1080]];
const themes = ['light', 'dark'];
const motions = ['no-preference', 'reduce'];

// inspect roda na página e devolve o que está errado na tela aberta. Com diálogo aberto, só ele conta:
// o resto está inerte.
async function inspect({ isReduced }) {
  const problems = new Set();
  const dialog = document.querySelector('dialog[open]');
  const scope = dialog ?? document.body;
  const scroller = dialog ?? document.scrollingElement;
  const describe = (node) => `${node.tagName.toLowerCase()}${node.className && typeof node.className === 'string' ? `.${node.className.trim().replace(/\s+/g, '.')}` : ''} "${(node.getAttribute('aria-label') ?? node.textContent).trim().replace(/\s+/g, ' ').slice(0, 40)}"`;
  const ancestors = (node) => {
    const found = [];
    for (let each = node; each && each !== document.documentElement; each = each.parentElement) {
      found.push(each);
    }
    return found;
  };

  const paint = () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  await paint();
  const animations = document.getAnimations();
  if (isReduced && animations.length) {
    problems.add(`movimento com prefers-reduced-motion: ${animations.length} animações`);
  }
  for (const animation of animations) {
    animation.effect.getComputedTiming().endTime === Infinity ? animation.cancel() : animation.finish();
  }
  const images = [...document.images];
  images.forEach((image) => (image.loading = 'eager'));
  // Trocar de largura ou de tema troca o arquivo do picture no meio da carga, e decode() recusa: tenta de novo.
  await Promise.all(images.map(async (image) => {
    for (let attempt = 0; attempt < 40 && !(image.complete && image.naturalWidth); attempt++) {
      await image.decode().catch(() => new Promise((resolve) => setTimeout(resolve, 50)));
    }
    if (!image.naturalWidth) {
      problems.add(`imagem quebrada: ${image.src}`);
    }
  }));
  await document.fonts.ready;
  scroller.scrollTo({ top: 0, left: 0, behavior: 'instant' });
  await paint();

  const root = document.documentElement;
  if (root.scrollWidth > root.clientWidth) {
    problems.add(`rolagem lateral: ${root.scrollWidth} em ${root.clientWidth} px`);
  }
  if (dialog) {
    const box = dialog.getBoundingClientRect();
    if (box.left < 0 || box.top < 0 || box.right > innerWidth || box.bottom > innerHeight) {
      problems.add('diálogo maior que a tela');
    }
    if (dialog.scrollWidth > dialog.clientWidth) {
      problems.add('rolagem lateral no diálogo');
    }
  }

  // Visível de verdade: fora os textos só para leitor de tela e o atalho que só aparece com foco.
  const isShown = (node) => node.checkVisibility({ visibilityProperty: true }) && !ancestors(node).some((each) => {
    const box = each.getBoundingClientRect();
    return (box.width <= 1 && box.height <= 1 && getComputedStyle(each).overflowX !== 'visible') || (each.matches('.skip') && box.bottom < 0);
  });
  const hides = (value) => ['hidden', 'clip'].includes(value);
  const scrolls = (value) => ['auto', 'scroll'].includes(value);

  // visiblePart corta o retângulo no que os ancestrais deixam ver. O que uma área rolável esconde é
  // alcançável, então não conta como corte; o que overflow hidden esconde conta.
  const visiblePart = (node, { left, top, right, bottom }) => {
    let isCut = false;
    let isScrollable = false;
    for (const each of ancestors(node)) {
      const { overflowX, overflowY, webkitLineClamp } = getComputedStyle(each);
      if (overflowX === 'visible' && overflowY === 'visible' || each === scroller) {
        continue;
      }
      // Corte com reticências é de propósito, e o texto inteiro está em outro lugar da tela.
      isScrollable ||= webkitLineClamp !== 'none';
      const box = each.getBoundingClientRect();
      isCut ||= !isScrollable && (hides(overflowX) && (left < box.left - 1 || right > box.right + 1) || hides(overflowY) && (top < box.top - 1 || bottom > box.bottom + 1));
      isScrollable ||= scrolls(overflowX) || scrolls(overflowY);
      [left, top, right, bottom] = [Math.max(left, box.left), Math.max(top, box.top), Math.min(right, box.right), Math.min(bottom, box.bottom)];
    }
    return { left, top, right, bottom, isCut, isScrollable };
  };

  const barOf = (node) => ancestors(node).find((each) => getComputedStyle(each).position === 'sticky');

  const lines = [];
  const walker = document.createTreeWalker(scope, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    const text = walker.currentNode;
    const owner = text.parentElement;
    if (!text.data.trim() || !isShown(owner)) {
      continue;
    }
    const holder = ancestors(owner).find((each) => !['inline', 'contents'].includes(getComputedStyle(each).display));
    const edge = holder.getBoundingClientRect();
    const range = document.createRange();
    range.selectNodeContents(text);
    const rects = [...range.getClientRects()];
    // Nome de objeto e endereço podem quebrar em qualquer letra; palavra comum, não.
    for (const { 0: word, index } of rects.length > 1 ? text.data.matchAll(/(?<!\S)[\p{L}\p{N}]{2,20}(?!\S)/gu) : []) {
      range.setStart(text, index);
      range.setEnd(text, index + word.length);
      if (new Set([...range.getClientRects()].filter(({ width }) => width >= 1).map(({ top }) => Math.round(top))).size > 1) {
        problems.add(`palavra partida: ${word}`);
      }
    }
    for (const rect of rects) {
      if (rect.width < 1 || rect.height < 1) {
        continue;
      }
      const part = visiblePart(owner, rect);
      if (part.isCut) {
        problems.add(`texto cortado: ${describe(owner)}`);
      }
      if (!part.isScrollable && (rect.left < -1 || rect.right > innerWidth + 1)) {
        problems.add(`texto fora da tela: ${describe(owner)}`);
      }
      if (!part.isScrollable && !scrolls(getComputedStyle(holder).overflowX) && (rect.left < edge.left - 1 || rect.right > edge.right + 1)) {
        problems.add(`texto vaza da caixa: ${describe(owner)}`);
      }
      if (part.right - part.left > 1 && part.bottom - part.top > 1) {
        lines.push({ text, owner, ...part });
      }
    }
  }

  // Sobreposição: dois textos no mesmo lugar. O retângulo da linha inclui a folga da fonte, tirada aqui.
  // Barra grudada tem fundo e passa por cima do que rola: só conta com texto da mesma barra.
  // Ficam de fora o aviso, que some em 6 segundos, e o atalho "Pular", que só existe com o foco nele.
  const isPassing = (node) => node.closest('.toasts, .skip');
  const inked = lines.filter(({ owner }) => !isPassing(owner)).map((line) => {
    const slack = (line.bottom - line.top) / 4;
    return { ...line, bar: barOf(line.owner), top: line.top + slack, bottom: line.bottom - slack };
  }).sort((first, second) => first.top - second.top);
  inked.forEach((line, position) => {
    for (let next = position + 1; next < inked.length && inked[next].top < line.bottom; next++) {
      const other = inked[next];
      if (other.text !== line.text && other.bar === line.bar && other.left < line.right - 1 && line.left < other.right - 1) {
        problems.add(`texto sobreposto: ${describe(line.owner)} e ${describe(other.owner)}`);
      }
    }
  });

  const controls = [];
  for (const control of scope.querySelectorAll('a[href], button, input, select, textarea, summary, video, [tabindex="0"]')) {
    if (!isShown(control)) {
      continue;
    }
    const target = control.closest('label') ?? control;
    const box = target.getBoundingClientRect();
    // Link no meio de uma frase tem a altura da linha: é a exceção "inline" da WCAG 2.5.8.
    const isInSentence = control.matches('a') && getComputedStyle(control).display === 'inline' && control.parentElement.textContent.trim() !== control.textContent.trim();
    if (!isInSentence && (box.width < 23.99 || box.height < 23.99)) {
      problems.add(`alvo menor que 24 px: ${describe(control)} ${Math.round(box.width)}x${Math.round(box.height)}`);
    }
    if (box.left < -1 || box.right > innerWidth + 1) {
      problems.add(`controle fora da tela: ${describe(control)}`);
    }
    const [first] = control.getClientRects();
    const part = visiblePart(control, first);
    if (part.right - part.left > 1 && part.bottom - part.top > 1) {
      controls.push({ owner: control, ...part });
    }
  }

  // Desce a tela inteira e confere o que está por cima do meio de cada linha e de cada controle.
  let pending = [...lines, ...controls];
  const view = dialog?.getBoundingClientRect() ?? { top: 0, bottom: innerHeight };
  for (let offset = 0; pending.length; offset += (view.bottom - view.top) * 0.6) {
    scroller.scrollTo({ top: offset, behavior: 'instant' });
    const moved = scroller.scrollTop;
    pending = pending.filter(({ owner, left, right, top, bottom }) => {
      const y = (top + bottom) / 2 - moved;
      if (y <= view.top + 1 || y >= view.bottom - 1) {
        return true;
      }
      const above = document.elementFromPoint((left + right) / 2, y);
      // Debaixo de uma barra grudada, a linha ainda aparece no passo seguinte da rolagem.
      const bar = above && barOf(above);
      if (bar && !bar.contains(owner)) {
        return true;
      }
      if (!above || !(owner.contains(above) || isPassing(above))) {
        problems.add(`coberto: ${describe(owner)} por ${above ? describe(above) : 'nada'}`);
      }
      return false;
    });
    if (moved + 1 < offset) {
      break;
    }
  }
  pending.forEach(({ owner }) => problems.add(`inalcançável com a rolagem: ${describe(owner)}`));
  scroller.scrollTo({ top: 0, behavior: 'instant' });

  // Contraste AA com as cores calculadas. Fundo em degradê sem cor sólida conta cor por cor.
  const brush = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
  const known = new Map();
  const rgba = (color) => {
    if (!known.has(color)) {
      brush.clearRect(0, 0, 1, 1);
      brush.fillStyle = color;
      brush.fillRect(0, 0, 1, 1);
      const [red, green, blue, alpha] = brush.getImageData(0, 0, 1, 1).data;
      known.set(color, [red, green, blue, alpha / 255]);
    }
    return known.get(color);
  };
  const over = ([red, green, blue, alpha], under) => [red, green, blue].map((value, index) => value * alpha + under[index] * (1 - alpha));
  const luminance = (color) => {
    const [red, green, blue] = color.map((value) => value / 255).map((value) => (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4));
    return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
  };
  const papers = (node) => {
    const layers = [];
    for (const each of [...ancestors(node), document.documentElement]) {
      const { backgroundColor, backgroundImage } = getComputedStyle(each);
      const solid = rgba(backgroundColor);
      const painted = solid[3] ? [solid] : [...backgroundImage.matchAll(/(?:rgba?|color|oklab)\([^()]*\)/g)].map(([color]) => rgba(color)).filter(([, , , alpha]) => alpha);
      if (painted.length) {
        layers.push(painted);
      }
      if (painted.length && painted.every(([, , , alpha]) => alpha === 1)) {
        break;
      }
    }
    return layers.reverse().reduce((under, painted) => painted.flatMap((color) => under.map((paper) => over(color, paper))), [[255, 255, 255]]);
  };
  const fields = controls.map(({ owner }) => owner).filter((control) => control.matches('input:not([type=checkbox], [type=radio]), select'));
  for (const owner of new Set([...lines.map((line) => line.owner), ...fields])) {
    if (owner.closest(':disabled')) {
      continue;
    }
    const { color, fontSize, fontWeight } = getComputedStyle(owner);
    const pixels = parseFloat(fontSize);
    const minimum = pixels >= 24 || (pixels >= 18.66 && Number(fontWeight) >= 700) ? 3 : 4.5;
    const [red, green, blue, alpha] = rgba(color);
    const opacity = ancestors(owner).reduce((total, each) => total * Number(getComputedStyle(each).opacity), alpha);
    for (const paper of papers(owner)) {
      const [high, low] = [luminance(over([red, green, blue, opacity], paper)), luminance(paper)].sort((first, second) => second - first);
      const found = (high + 0.05) / (low + 0.05);
      if (found < minimum) {
        problems.add(`contraste ${found.toFixed(2)}, mínimo ${minimum}: ${describe(owner)}`);
      }
    }
  }
  return [...problems];
}

function watch(page) {
  const problems = [];
  page.on('pageerror', (error) => problems.push(`erro na página: ${error.message}`));
  page.on('console', (message) => message.type() === 'error' && problems.push(`erro no console: ${message.text()}`));
  return problems;
}

async function shoot(page, name, width, theme) {
  const folder = process.env.PRINTS;
  if (!folder || test.info().project.name !== 'chromium' || ![320, 375, 768, 1440].includes(width)) {
    return;
  }
  const session = await page.context().newCDPSession(page);
  // A página e o design system saem inteiros. Do console, em tela larga e com diálogo, só o que cabe na tela; no resto, as primeiras fichas.
  const { y, height } = await page.evaluate((limit) => {
    if (document.querySelector('dialog[open]')) {
      return { y: scrollY, height: innerHeight };
    }
    return { y: 0, height: Math.min(document.documentElement.scrollHeight, limit ?? innerHeight) };
  }, /^(site|design)/.test(name) ? 12_000 : (width < 1024 && name !== 'top' && 2400) || null);
  const { data } = await session.send('Page.captureScreenshot', { format: 'webp', quality: 80, captureBeyondViewport: true, clip: { x: 0, y, width, height, scale: 1 } });
  await session.detach();
  mkdirSync(folder, { recursive: true });
  writeFileSync(join(folder, `${name}-${width}-${theme}.webp`), data, 'base64');
}

// sweep passa a tela por todas as combinações. reopen refaz, em cada uma, o que não sobrevive à troca.
async function sweep(page, name, { reopen, also } = {}) {
  for (const [width, height] of sizes) {
    for (const colorScheme of themes) {
      for (const reducedMotion of motions) {
        await page.setViewportSize({ width, height });
        await page.emulateMedia({ colorScheme, reducedMotion });
        await reopen?.();
        const where = `${name}, ${width} px, ${colorScheme}, movimento ${reducedMotion}`;
        await also?.({ width, colorScheme, reducedMotion, where });
        expect.soft(await page.evaluate(inspect, { isReduced: reducedMotion === 'reduce' }), where).toEqual([]);
        if (reducedMotion === 'reduce') {
          await shoot(page, name, width, colorScheme);
        }
      }
    }
  }
}

const button = (page, name) => page.getByRole('button', { name, exact: true });
const click = (name) => (page) => button(page, name).click();
const at = (path) => (url) => url.pathname === path;
const answer = (path, json, status = 200) => (page) => page.route(at(path), (route) => route.fulfill({ status, json }));

async function openLink(page) {
  await button(page, 'Link assinado de configuracao.tar').click();
  await expect(page.getByText('Vale por')).toBeVisible();
}

async function pickLongFile(page) {
  await button(page, 'Enviar arquivos').click();
  await page.locator('#dialog input[type=file]').setInputFiles({ name: longName, mimeType: 'application/pdf', buffer: Buffer.from('conteúdo') });
  await button(page, 'Enviar').click();
}

// Cada tela do console: endereço, o que preparar antes, como chegar no estado e o texto que prova que chegou.
// failsOnPurpose são os estados de erro: o navegador anota no console a resposta recusada que os provoca.
const screens = [
  { name: 'login', isAnonymous: true, sees: 'Entre com a chave raiz' },
  { name: 'login-refused', isAnonymous: true, failsOnPurpose: true, sees: 'Muitas senhas erradas', open: async (page) => {
    await page.route(at('/api/session'), (route) => (route.request().method() === 'POST' ? route.fulfill({ status: 429, json: { error: 'Muitas senhas erradas. Tente de novo em 60 segundos.' } }) : route.continue()));
    await page.getByLabel('Chave de acesso').fill('admin');
    await page.getByLabel('Segredo').fill('errado');
    await button(page, 'Entrar').click();
  } },
  { name: 'buckets', sees: longBucket },
  { name: 'buckets-skip', sees: 'Pular para o conteúdo', open: (page) => page.locator('.skip').focus() },
  { name: 'buckets-empty', before: answer('/api/buckets', []), sees: 'Nenhum bucket ainda' },
  { name: 'loading', before: (page) => page.route(at('/api/buckets'), () => {}), open: (page) => expect(page.locator('.loading')).toBeVisible() },
  { name: 'failure', failsOnPurpose: true, before: (page) => page.route(at('/api/buckets'), (route) => route.abort()), sees: 'Não deu para carregar' },
  { name: 'logout-refused', failsOnPurpose: true, before: (page) => page.route(at('/api/session'), (route) => (route.request().method() === 'DELETE' ? route.abort() : route.continue())), sees: longBucket, reopen: async (page) => {
    // O aviso some em 6 segundos: cada medida pede um novo.
    await page.locator('.toast').evaluateAll((toasts) => toasts.forEach((toast) => toast.remove()));
    await button(page, 'Sair').click();
    await expect(page.getByText('Você ainda não saiu')).toBeVisible();
  } },
  { name: 'delete-bucket', open: click(`Apagar ${longBucket}`), sees: 'Só um bucket vazio' },
  { name: 'objects', hash: '#/b/backups', sees: 'configuracao.tar' },
  { name: 'many-objects', hash: '#/b/artefatos-de-build', open: click('Carregar mais'), sees: 'pacote-0230.zip' },
  { name: 'deep-folder', hash: `#/b/backups?prefix=${encodeURIComponent(deepFolder)}`, sees: 'anexo.pdf' },
  { name: 'bucket-empty', hash: `#/b/${longBucket}`, sees: 'Bucket vazio' },
  { name: 'versions', hash: '#/b/fotos?prefix=viagem/&versions=1', sees: 'Marcador de exclusão' },
  { name: 'delete-object', hash: '#/b/backups', open: click(`Apagar ${longName}`), sees: 'Não há como desfazer' },
  { name: 'restore-over', hash: '#/b/suspenso?versions=1', open: (page) => page.getByRole('button', { name: /^Restaurar notas/ }).click(), sees: 'substituída de vez' },
  { name: 'drawer', hash: '#/b/backups', open: click(longName), sees: 'cada um com SHA-256' },
  { name: 'drawer-damaged', hash: '#/b/backups', open: click('imagem-do-servidor.tar.zst'), sees: 'Há um bloco com dano' },
  { name: 'drawer-versions', hash: '#/b/fotos?prefix=viagem/', open: click(longName), sees: 'Restaurar' },
  { name: 'link', hash: '#/b/backups', open: openLink, sees: 'Vale por' },
  { name: 'link-ready', hash: '#/b/backups', open: async (page) => { await openLink(page); await button(page, 'Gerar link').click(); }, sees: 'X-Amz-Signature' },
  { name: 'link-refused', hash: '#/b/backups', failsOnPurpose: true, before: answer('/api/buckets/backups/link', { error: 'Endereço inválido. Use http:// ou https:// e o nome do servidor, sem caminho.' }, 400), open: async (page) => { await openLink(page); await button(page, 'Gerar link').click(); }, sees: 'Endereço inválido' },
  { name: 'upload', hash: '#/b/backups', open: click('Enviar arquivos'), sees: 'Até 5 GiB cada' },
  { name: 'uploading', hash: '#/b/backups', before: (page) => page.route(at('/api/buckets/backups/object'), () => {}), open: pickLongFile, sees: 'Enviando 1 de 1' },
  { name: 'upload-refused', hash: '#/b/backups', failsOnPurpose: true, before: answer('/api/buckets/backups/object', { error: 'O espaço livre chegou à reserva.' }, 507), open: pickLongFile, sees: 'O espaço livre chegou à reserva' },
  { name: 'keys', hash: '#/keys', sees: 'Somente leitura' },
  { name: 'keys-empty', hash: '#/keys', before: answer('/api/keys', []), sees: 'Nenhuma chave extra' },
  { name: 'key-created', hash: '#/keys', before: (page) => page.route(at('/api/keys'), (route) => (route.request().method() === 'POST' ? route.fulfill({ json: { accessKey: 'BLOBYARDEXEMPLO23456', secret: 'exemplo-de-segredo-com-quarenta-caracteres' } }) : route.continue())), open: click('Criar chave'), sees: 'Copie o segredo agora' },
  { name: 'key-revoke', hash: '#/keys', open: (page) => page.getByRole('button', { name: /^Revogar/ }).first().click(), sees: 'para de funcionar' },
  { name: 'health', hash: '#/health', sees: 'video-do-evento.mp4' },
  { name: 'health-suspended', hash: '#/health', before: (page) => page.route(at('/api/health'), async (route) => {
    const response = await route.fetch();
    const health = await response.json();
    const lastScrub = { finished: '2026-12-22T03:10:00Z', versions: 1284, corrupt: 0, unverified: 0, orphans: 2, uploads: 1 };
    await route.fulfill({ json: { ...health, free: health.reserve, writesSuspended: true, corrupted: [], uploads: [], lastScrub } });
  }), sees: 'Escrita suspensa' },
];

for (const { name, hash = '#/', isAnonymous, failsOnPurpose, before, open, sees, reopen } of screens) {
  test(`console: ${name}`, async ({ page, context }) => {
    const problems = watch(page);
    if (!isAnonymous) {
      const [cookie, value] = process.env.QA_COOKIE.split('=');
      await context.addCookies([{ name: cookie, value, url: process.env.QA_CONSOLE }]);
    }
    await before?.(page);
    await page.goto(`${process.env.QA_CONSOLE}/${hash}`);
    await expect(page.locator(isAnonymous ? 'form' : '#content > *').first()).toBeVisible();
    await open?.(page);
    if (sees) {
      await expect(page.getByText(sees).filter({ visible: true }).first()).toBeVisible();
    }
    await sweep(page, name, {
      reopen: reopen && (() => reopen(page)),
      also: async ({ where }) => {
        if (!isAnonymous && !await page.locator('dialog[open]').count()) {
          await expect.soft(page.locator('.sections a, h1#title').filter({ visible: true }), where).toHaveCount(3);
        }
      },
    });
    expect(problems.filter((problem) => !failsOnPurpose || !/Failed to load resource|access control checks|NetworkError/.test(problem))).toEqual([]);
  });
}

const site = process.env.SITE_URL ?? `${process.env.QA_PAGES}/site/`;

test('página: site', async ({ page }) => {
  const problems = watch(page);
  await sweep(page, 'site', {
    reopen: () => page.goto(site),
    also: async ({ width, colorScheme, reducedMotion, where }) => {
      await expect.soft(page.locator('.sign, .top .button').filter({ visible: true }), where).toHaveCount(4);
      const command = await page.locator('.gate pre code').evaluate((code) => {
        const range = document.createRange();
        range.selectNodeContents(code);
        return { drawn: Math.round(range.getBoundingClientRect().height / parseFloat(getComputedStyle(code).lineHeight)), written: code.textContent.split('\n').length };
      });
      // No celular o comando quebra a linha em vez de rolar de lado; o botão copia o texto certo.
      if (width >= 768) {
        expect.soft(command.drawn, `${where}: comando de "Rodar" quebrado no meio`).toBe(command.written);
      }
      expect.soft(await page.evaluate(() => document.fonts.check('800 20px "National Park"')), where).toBe(true);
      if (reducedMotion === 'reduce') {
        // Só a primeira dobra, que é a do README.
        await shoot(page, 'top', width, colorScheme);
      }
      expect.soft(await page.locator('h1').boundingBox().then((box) => box.width), where).toBeLessThanOrEqual(width);
      const title = await page.locator('h1').boundingBox();
      const reading = await page.locator('.reading').boundingBox();
      expect.soft(title.y + title.height, `${where}: título fora da primeira tela`).toBeLessThanOrEqual(reading.y);
    },
  });
  expect(problems).toEqual([]);
});

test('página: site-byte', async ({ page }) => {
  const problems = watch(page);
  await page.goto(site);
  await page.getByLabel('Trocar um byte').check();
  await expect(page.getByText('O hash do bloco 2 não bate')).toBeVisible();
  await page.locator('.skip').focus();
  await sweep(page, 'site-byte');
  expect(problems).toEqual([]);
});

test('página: o pátio anda pelas setas e a leitura acompanha', async ({ page }) => {
  await page.goto(site);
  const [first, second] = [0, 1].map((position) => page.locator('.a .box').nth(position));
  await first.focus();
  await expect(page.locator('.reading strong')).toHaveText('acervo-2026-10.tar.zst');
  await page.keyboard.press('ArrowRight');
  await expect(second).toBeFocused();
  await expect(second).toHaveClass(/picked/);
  await expect(page.locator('.map .picked')).toHaveCount(1);
  await expect(page.locator('.reading strong')).toHaveText('acervo-2026-11.tar.zst');
  await page.keyboard.press('End');
  await expect(page.locator('.a .box').last()).toBeFocused();
  await expect(page.locator('.a .box[tabindex="0"]')).toHaveCount(1);
});

// sign devolve o que está desenhado por cima do contêiner, ou none.
function sign(box) {
  const { content, display } = getComputedStyle(box, '::after');
  return display === 'none' ? display : content;
}

test('página: a leitura mostra a prova de cada quadra em texto limpo, e o dano leva o sinal', async ({ page }) => {
  await page.goto(site);
  for (const [block, proof] of [['.a', /SHA-256/], ['.b', /ETag [0-9a-f]{12}$/], ['.c', /versões guardadas/]]) {
    await page.locator(`${block} .box`).first().focus();
    await expect(page.locator('.reading .proof')).toHaveText(proof);
    await expect(page.locator('.reading')).not.toContainText('&');
  }
  const proofs = await page.locator('.b .box').evaluateAll((boxes) => boxes.map((box) => box.dataset.proof));
  expect(proofs.filter((proof) => !/ETag [0-9a-f]{12}$/.test(proof))).toEqual([]);
  expect(await page.locator('.box.damaged').evaluate(sign)).toContain('!');
});

test('console: o contêiner com dano leva o sinal no pátio em pé', async ({ page, context }) => {
  const [name, value] = process.env.QA_COOKIE.split('=');
  await context.addCookies([{ name, value, url: process.env.QA_CONSOLE }]);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${process.env.QA_CONSOLE}/#/b/backups`);
  expect(await page.locator('.lane .damaged').evaluate(sign)).toContain('!');
  await page.locator('.lane .damaged').evaluate((box) => (box.style.flex = '0 0 6px'));
  expect(await page.locator('.lane .damaged').evaluate(sign)).toBe('none');
});

// focused devolve o controle com foco e se ele está inteiro à vista: em cima, no meio e embaixo.
// O WebKit só rola até o foco num temporizador depois da tecla, e no Linux a leitura chegava antes dele.
// O setTimeout entra na fila atrás dessa rolagem, e o quadro seguinte já traz as barras no lugar.
async function focused() {
  await new Promise((resolve) => setTimeout(() => requestAnimationFrame(resolve)));
  const node = document.activeElement;
  const { left, top, width, height } = node.getClientRects()[0];
  const isWhole = [top + 1, top + height / 2, top + height - 1].every((y) => node.contains(document.elementFromPoint(left + width / 2, y)));
  return { name: node.getAttribute('aria-label') ?? node.textContent, isWhole };
}

// walk aperta a tecla várias vezes e devolve as paradas que uma barra grudada ou a borda da tela cobriu.
async function walk(page, key, times) {
  const names = new Set();
  const hidden = [];
  for (let count = 0; count < times; count++) {
    await page.keyboard.press(key);
    const { name, isWhole } = await page.evaluate(focused);
    names.add(name);
    if (!isWhole) {
      hidden.push(name);
    }
  }
  return { stops: names.size, hidden };
}

test('página: o contêiner com foco nunca fica atrás da linha de leitura', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  for (const [width, height] of [...sizes, [1366, 650], [375, 667]]) {
    await page.setViewportSize({ width, height });
    await page.goto(site);
    for (const block of ['.a', '.b', '.c']) {
      const where = `quadra ${block}, ${width}x${height}`;
      const count = await page.locator(`${block} .box`).filter({ visible: true }).count();
      await page.locator(`${block} .box`).first().focus();
      expect.soft((await page.evaluate(focused)).isWhole, `${where}: primeiro contêiner`).toBe(true);
      const ahead = await walk(page, 'ArrowRight', count - 1);
      expect.soft(ahead, where).toEqual({ stops: count - 1, hidden: [] });
      expect.soft((await walk(page, 'ArrowLeft', count - 1)).hidden, `${where}, voltando`).toEqual([]);
    }
  }
});

test('página: copiar os comandos levanta a cancela', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text) => (window.copied = text) } }));
  await page.goto(site);
  await button(page, 'Copiar comandos').click();
  await expect(button(page, 'Copiado')).toBeVisible();
  await expect(page.locator('.gate')).toHaveClass(/open/);
  expect(await page.evaluate(() => window.copied)).toMatch(/^git clone .*\n[\s\S]*serve --data \.\/dados$/);
});

// No WebKit, como no Safari, o Tab só passa por links e botões com Option.
const back = (browserName) => (browserName === 'webkit' ? 'Alt+Shift+Tab' : 'Shift+Tab');

test('console: voltando com Shift+Tab, o foco não some atrás das barras', async ({ page, context, browserName }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const [name, value] = process.env.QA_COOKIE.split('=');
  await context.addCookies([{ name, value, url: process.env.QA_CONSOLE }]);
  for (const [width, height] of [[1440, 900], [1024, 768], [768, 1024], [375, 812]]) {
    await page.setViewportSize({ width, height });
    await page.goto(`${process.env.QA_CONSOLE}/#/b/artefatos-de-build`);
    await page.locator('#content tbody tr').nth(60).getByRole('button').last().focus();
    const { stops, hidden } = await walk(page, back(browserName), 150);
    expect.soft(stops, `${width} px`).toBeGreaterThan(100);
    expect.soft(hidden, `${width} px`).toEqual([]);
    await page.goto('about:blank');
  }

  await page.setViewportSize({ width: 1024, height: 500 });
  await page.goto(`${process.env.QA_CONSOLE}/#/b/fotos?prefix=viagem/`);
  await button(page, longName).click();
  await expect(page.getByText('Restaurar').first()).toBeVisible();
  await page.locator('#drawer button').last().focus();
  const { stops, hidden } = await walk(page, back(browserName), await page.locator('#drawer :is(button, a, input, select)').filter({ visible: true }).count() - 1);
  expect.soft(stops, 'gaveta').toBeGreaterThan(4);
  expect.soft(hidden, 'gaveta').toEqual([]);
});

test('console: tocar no contêiner leva a tabela até a linha dele', async ({ page, context }) => {
  const [name, value] = process.env.QA_COOKIE.split('=');
  await context.addCookies([{ name, value, url: process.env.QA_CONSOLE }]);
  await page.goto(`${process.env.QA_CONSOLE}/#/b/artefatos-de-build`);
  const last = page.locator('#content tbody tr').last();
  await expect(last).not.toBeInViewport();
  const lane = await page.locator('.lane').boundingBox();
  await page.mouse.click(lane.x + lane.width / 2, lane.y + lane.height - 10);
  await expect(last).toBeInViewport();
});

test('página: design-system', async ({ page }) => {
  const problems = watch(page);
  await page.goto(`${process.env.QA_PAGES}/docs/design-system.html`);
  await sweep(page, 'design-system');
  expect(problems).toEqual([]);
});

// A prova de que a inspeção pega o que promete: cada estrago tem de aparecer com o nome dele.
const damages = [
  ['rolagem lateral', 'body { overflow: visible } footer p { width: 1200px; max-width: none }'],
  ['texto fora da tela', '.top p { width: 1200px }'],
  ['texto cortado', '.top p { height: 20px; overflow: hidden }'],
  ['texto vaza da caixa', '.button { width: 40px; padding: 0 }'],
  ['palavra partida', 'h1 { width: 60px; overflow-wrap: anywhere }'],
  ['texto sobreposto', '.plate p { margin-top: -60px }'],
  ['coberto', '.top { position: relative } .top::after { content: ""; position: absolute; inset: 0; background: var(--ground); z-index: 9 }'],
  ['alvo menor que 24 px', '.brand { height: 18px; min-height: 0 }'],
  ['controle fora da tela', '.button { position: relative; left: 340px }'],
  ['contraste', '.top p { color: #8a8a8a }'],
  ['movimento', 'h1 { animation: lower 9s infinite !important }'],
  ['imagem quebrada', ''],
];
for (const [problem, style] of damages) {
  test(`inspeção acusa ${problem}`, async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await page.emulateMedia({ colorScheme: 'light', reducedMotion: 'reduce' });
    await page.goto(`${process.env.QA_PAGES}/site/`);
    expect(await page.evaluate(inspect, { isReduced: true })).toEqual([]);
    if (style) {
      await page.addStyleTag({ content: style });
    } else {
      await page.locator('.brand img').evaluate((image) => (image.src = 'nao-existe.svg'));
    }
    expect((await page.evaluate(inspect, { isReduced: true })).filter((found) => found.startsWith(problem))).not.toEqual([]);
  });
}
