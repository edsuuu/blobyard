// Abre a página em 375, 768 e 1440 px, nos dois temas, e confere largura, imagens, fonte e movimento
// reduzido. CAPTURE=1 também grava os prints em docs/evidencias/design.
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname } from 'node:path';
import { Browser, sleep } from './cdp.mjs';

const root = new URL('..', import.meta.url);
const types = { '.html': 'text/html', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2', '.mp4': 'video/mp4' };
const site = createServer((request, response) => {
  const { pathname } = new URL(request.url, 'http://localhost');
  try {
    const content = readFileSync(new URL(`site${pathname === '/' ? '/index.html' : pathname}`, root));
    response.writeHead(200, { 'content-type': types[extname(pathname) || '.html'] ?? 'application/octet-stream' }).end(content);
  } catch {
    response.writeHead(404).end();
  }
});

let browser;
const media = (theme, motion) => browser.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: theme }, { name: 'prefers-reduced-motion', value: motion }] });
const resize = (width, height) => browser.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });

async function shoot(name, clip) {
  if (!process.env.CAPTURE) {
    return;
  }
  const { data } = await browser.send('Page.captureScreenshot', { format: 'webp', quality: 80, captureBeyondViewport: true, ...(clip && { clip: { ...clip, scale: 1 } }) });
  writeFileSync(new URL(`docs/evidencias/design/${name}.webp`, root), data, 'base64');
}

// O contêiner em cobre chega pendurado no pórtico nos primeiros segundos. Com a animação parada no meio
// do caminho, nada do pátio pode aparecer por cima da moldura do print.
async function assertGantryStaysBehind(width, label) {
  for (const moment of [1400, 1900, 2000, 2500]) {
    const covered = await browser.evaluate(`(() => {
      const moving = document.getAnimations().filter((animation) => ['carry', 'leave'].includes(animation.animationName));
      moving.forEach((animation) => { animation.pause(); animation.currentTime = ${moment}; });
      const { left, top, right, bottom } = document.querySelector('.shot').getBoundingClientRect();
      let count = 0;
      for (let x = left + 1; x < right; x += 2) {
        for (let y = top + 1; y < Math.min(bottom, innerHeight); y += 40) {
          count += Boolean(document.elementFromPoint(x, y)?.closest('.yard'));
        }
      }
      return { count, moving: moving.length };
    })()`);
    assert.equal(covered.moving, 2, 'a animação do pórtico não foi achada');
    assert.equal(covered.count, 0, `em ${width}px, tema ${label}, o pórtico cobre o print aos ${moment} ms`);
    if (width === 1440 && moment === 1900) {
      await shoot(`pagina-${width}-${label}-portico`, { x: 0, y: 0, width, height: 900 });
    }
  }
  await browser.evaluate(`document.getAnimations().forEach((animation) => animation.finish())`);
}

async function check(width, theme, label) {
  const height = width === 375 ? 812 : 900;
  await resize(width, height);
  await media(theme, 'no-preference');
  await browser.send('Page.navigate', { url: `http://127.0.0.1:${site.address().port}/` });
  await sleep(500);
  await assertGantryStaysBehind(width, label);
  const found = await browser.evaluate(`(async () => {
    const images = [...document.images];
    images.forEach((image) => (image.loading = 'eager'));
    await Promise.all(images.map((image) => image.decode()));
    return { scroll: document.documentElement.scrollWidth, height: document.documentElement.scrollHeight, font: document.fonts.check('800 20px "National Park"') };
  })()`);
  assert.ok(found.scroll <= width, `em ${width}px a página rola na lateral: ${found.scroll}`);
  assert.ok(found.font, 'a fonte do título não carregou');
  const command = await browser.evaluate(`(() => {
    const code = document.querySelector('.run pre code');
    const range = document.createRange();
    range.selectNodeContents(code);
    return { drawn: Math.round(range.getBoundingClientRect().height / parseFloat(getComputedStyle(code).lineHeight)), written: code.textContent.split('\\n').length };
  })()`);
  assert.equal(command.drawn, command.written, `em ${width}px um comando de "Rodar" quebra no meio`);
  await shoot(`pagina-${width}-${label}-dobra`, { x: 0, y: 0, width, height });
  await shoot(`pagina-${width}-${label}`, { x: 0, y: 0, width, height: found.height });

  const box = await browser.evaluate(`(() => {
    document.querySelector('.flip input').click();
    const { top, height } = document.querySelector('.segment').getBoundingClientRect();
    return { y: top + scrollY, height };
  })()`);
  await sleep(600);
  await shoot(`pagina-${width}-${label}-byte`, { x: 0, width, ...box });

  await media(theme, 'reduce');
  const moving = await browser.evaluate(`document.getAnimations().length`);
  assert.equal(moving, 0, 'sobrou movimento com prefers-reduced-motion');
}

try {
  await new Promise((resolve) => site.listen(4168, '127.0.0.1', resolve));
  browser = await Browser.launch();
  for (const domain of ['Page', 'Runtime']) {
    await browser.send(`${domain}.enable`);
  }
  for (const width of [375, 768, 1440]) {
    await check(width, 'light', 'claro');
    await check(width, 'dark', 'escuro');
  }
  console.log('página: 375, 768 e 1440 px nos dois temas: ok');
} catch (error) {
  console.error(error);
  process.exitCode = 1;
} finally {
  await browser?.close();
  site.close();
  site.closeAllConnections();
}
