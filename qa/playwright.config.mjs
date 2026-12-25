import { mkdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { defineConfig } from '@playwright/test';

// No macOS o Firefox não abre se não conseguir criar a pasta dele em ~/Library: aqui ele usa esta.
// Fica fora de node_modules: o macOS proíbe apagar as pastas que o Firefox cria nela, e o npm ci falharia.
const firefoxHome = fileURLToPath(new URL('.firefox', import.meta.url));
mkdirSync(firefoxHome, { recursive: true });

export default defineConfig({
  testMatch: 'screens.spec.mjs',
  globalSetup: './setup.mjs',
  outputDir: 'results',
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  workers: 2,
  timeout: 120_000,
  reporter: 'list',
  use: { locale: 'pt-BR', timezoneId: 'America/Sao_Paulo' },
  projects: [
    { name: 'chromium', use: { browserName: 'chromium' } },
    { name: 'firefox', use: { browserName: 'firefox', launchOptions: { env: { ...process.env, CFFIXED_USER_HOME: firefoxHome } } } },
    { name: 'webkit', use: { browserName: 'webkit' } },
  ],
});
