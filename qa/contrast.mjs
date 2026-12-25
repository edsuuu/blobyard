// Confere o contraste WCAG 2.1 dos tokens de cor do console, nos temas claro e escuro.
import { readFileSync } from 'node:fs';

const css = readFileSync(new URL('../internal/console/web/app.css', import.meta.url), 'utf8');

const tokensIn = (block) => Object.fromEntries([...block.matchAll(/--([\w-]+):\s*(#[0-9a-f]{6})\b/gi)].map(([, name, color]) => [name, color]));

const light = css.match(/^:root\s*\{[^}]*\}/m)?.[0];
const dark = css.match(/prefers-color-scheme:\s*dark\)\s*\{\s*:root\s*\{[^}]*\}/)?.[0];
if (!light || !dark) {
  console.error('app.css precisa de um bloco :root e de um :root dentro de prefers-color-scheme: dark');
  process.exit(1);
}

const surfaces = ['fundo', 'superficie', 'metal', 'metal-luz'];
// Texto pede 4,5; contorno de controle, foco e contêiner sobre o chão pedem 3.
const pairs = [
  ...['texto', 'texto-suave'].flatMap((ink) => surfaces.map((paper) => [ink, paper, 4.5])),
  ...['cobre', 'ok', 'perigo', 'aviso'].flatMap((ink) => ['fundo', 'superficie'].map((paper) => [ink, paper, 4.5])),
  ['sobre-cobre', 'cobre', 4.5],
  ...['borda-forte', 'cobre'].flatMap((ink) => surfaces.map((paper) => [ink, paper, 3])),
  ...['aco', 'nervura'].flatMap((roof) => [['sobre-aco', roof, 4.5], [roof, 'metal', 3], [roof, 'superficie', 3]]),
];

const luminance = (hex) => {
  const channels = [1, 3, 5].map((start) => parseInt(hex.slice(start, start + 2), 16) / 255);
  const [red, green, blue] = channels.map((value) => (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4));
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
};

const ratio = (first, second) => {
  const [high, low] = [luminance(first), luminance(second)].sort((a, b) => b - a);
  return (high + 0.05) / (low + 0.05);
};

const lightTokens = tokensIn(light);
let failed = 0;
for (const [theme, tokens] of [['claro', lightTokens], ['escuro', { ...lightTokens, ...tokensIn(dark) }]]) {
  for (const [ink, paper, minimum] of pairs) {
    if (!tokens[ink] || !tokens[paper]) {
      console.error(`${theme}: falta o token --${tokens[ink] ? paper : ink}`);
      failed++;
      continue;
    }
    const found = ratio(tokens[ink], tokens[paper]);
    const passes = found >= minimum;
    failed += passes ? 0 : 1;
    console.log(`${passes ? 'ok   ' : 'FALHA'} ${theme.padEnd(6)} ${ink} sobre ${paper}: ${found.toFixed(2)} (mínimo ${minimum})`);
  }
}

if (failed) {
  console.error(`${failed} par(es) abaixo de AA`);
  process.exit(1);
}
console.log(`contraste AA: ${pairs.length * 2} pares conferidos`);
