// Confere a página estática: estrutura, textos alternativos, nenhum recurso de fora, mídias
// listadas em site/media/README.md e o yard.css igual ao do console. MEDIA=1 exige toda mídia.
import { existsSync, readFileSync } from 'node:fs';

const root = new URL('..', import.meta.url);
const read = (path) => readFileSync(new URL(path, root), 'utf8');
const html = read('site/index.html');
const css = read('site/yard.css') + read('site/site.css');
const listed = [...read('site/media/README.md').matchAll(/`([\w-]+\.(?:png|mp4|webp))`/g)].map(([, name]) => `media/${name}`);
const failures = [];
const check = (passes, message) => passes || failures.push(message);

const tags = (name) => [...html.matchAll(new RegExp(`<${name}\\b[^>]*>`, 'g'))].map(([tag]) => tag);
const attribute = (tag, name) => tag.match(new RegExp(`\\s${name}="([^"]*)"`))?.[1];

check(/<html lang="pt-BR">/.test(html), 'falta lang="pt-BR"');
check(tags('h1').length === 1, 'a página precisa de um h1, e só um');
check(tags('main').length === 1 && /<title>[^<]+<\/title>/.test(html), 'falta main ou title');
check(tags('meta').some((tag) => attribute(tag, 'name') === 'viewport'), 'falta o meta viewport');

for (const tag of tags('img')) {
  const isDecorative = attribute(tag, 'alt') === '' && attribute(tag, 'src') === 'favicon.svg';
  check(isDecorative || attribute(tag, 'alt')?.length > 0, `imagem sem texto alternativo: ${tag}`);
}
// No celular o print de 1440 px fica ilegível: cada picture precisa da versão de tela estreita.
for (const [picture] of html.matchAll(/<picture>[\s\S]*?<\/picture>/g)) {
  const isNarrow = /-375-light\.webp$/.test(attribute(picture.match(/<img\b[^>]*>/)[0], 'src'));
  check(isNarrow || /<source media="\(max-width: 700px\)[" ]/.test(picture), `picture sem print para tela estreita: ${attribute(picture.match(/<img\b[^>]*>/)[0], 'src')}`);
}
for (const tag of tags('video')) {
  check(/\scontrols\b/.test(tag) && !/\sautoplay\b/.test(tag), 'vídeo precisa de controles e não pode tocar sozinho');
  check(attribute(tag, 'aria-label')?.length > 0, 'vídeo sem rótulo');
}

const resources = [
  ...['img', 'source', 'video', 'script', 'iframe'].flatMap(tags).flatMap((tag) => ['src', 'srcset', 'poster'].map((name) => attribute(tag, name))),
  ...tags('link').map((tag) => attribute(tag, 'href')),
  ...[...css.matchAll(/url\(([^)]+)\)/g)].map(([, url]) => url.replace(/["']/g, '')),
].filter(Boolean);
for (const resource of resources) {
  if (/^(https?:)?\/\//.test(resource)) {
    failures.push(`recurso externo: ${resource}`);
    continue;
  }
  if (resource.startsWith('media/')) {
    check(listed.includes(resource), `mídia fora do README.md: ${resource}`);
    if (resource.endsWith('.mp4')) {
      continue;
    }
  }
  check(existsSync(new URL(`site/${resource}`, root)), `arquivo ausente: ${resource}`);
}

for (const tag of tags('a')) {
  const href = attribute(tag, 'href');
  if (href.startsWith('#')) {
    check(html.includes(`id="${href.slice(1)}"`), `âncora sem destino: ${href}`);
  } else if (!href.startsWith('https://')) {
    check(existsSync(new URL(`site/${href}`, root)), `link quebrado: ${href}`);
  }
}

for (const name of ['yard.css', 'fonts/national-park-800.woff2', 'fonts/OFL.txt']) {
  const [page, console_] = ['site', 'internal/console/web'].map((folder) => readFileSync(new URL(`${folder}/${name}`, root)));
  check(page.equals(console_), `site/${name} difere de internal/console/web/${name}: copie um por cima do outro`);
}

if (process.env.MEDIA === '1') {
  for (const path of listed) {
    const file = new URL(`site/${path}`, root);
    if (!existsSync(file)) {
      failures.push(`mídia listada e ausente: ${path}`);
      continue;
    }
    if (path.endsWith('.png')) {
      // A largura está nos bytes 16 a 19 do PNG, dentro do IHDR.
      check(readFileSync(file).readUInt32BE(16) >= 800, `menos de 800 px de largura: ${path}`);
    }
  }
}

if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log(`página conferida: ${resources.length} recursos, ${listed.length} mídias listadas`);
