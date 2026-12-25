// O pátio responde a ponteiro, toque e teclado: cada quadra é uma parada do Tab, e as setas andam nela.
const reading = document.querySelector('.reading');

function pick(box) {
  document.querySelector('.map .picked')?.classList.remove('picked');
  box.classList.add('picked');
  const label = box.getAttribute('aria-label');
  const split = label.lastIndexOf(', ');
  reading.querySelector('strong').textContent = label.slice(0, split);
  reading.querySelector('.size').textContent = label.slice(split + 2);
  reading.querySelector('.proof').textContent = box.dataset.proof;
}

const steps = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1, Home: -Infinity, End: Infinity };

for (const block of document.querySelectorAll('.block')) {
  const boxes = [...block.querySelectorAll('.box')];
  block.addEventListener('pointerover', ({ target }) => target.matches('.box') && pick(target));
  block.addEventListener('focusin', ({ target }) => {
    if (target.matches('.box')) {
      boxes.forEach((box) => (box.tabIndex = box === target ? 0 : -1));
      pick(target);
      // O Firefox não rola até o contêiner que já aparece em parte, mesmo com metade atrás da leitura.
      if (target.matches(':focus-visible')) {
        target.scrollIntoView({ block: 'nearest' });
      }
    }
  });
  block.addEventListener('keydown', (event) => {
    if (!(event.key in steps) || !event.target.matches('.box')) {
      return;
    }
    event.preventDefault();
    const shown = boxes.filter((box) => box.checkVisibility());
    const next = shown.indexOf(event.target) + steps[event.key];
    shown[Math.min(Math.max(next, 0), shown.length - 1)].focus();
  });
}

const copy = document.querySelector('.copy');
copy.hidden = !navigator.clipboard;
copy.addEventListener('click', async () => {
  const code = document.querySelector('.gate pre code');
  const isCopied = await navigator.clipboard.writeText(code.textContent).then(() => true, () => false);
  if (!isCopied) {
    getSelection().selectAllChildren(code);
  }
  copy.textContent = isCopied ? 'Copiado' : 'Selecionado: copie pelo teclado';
  copy.closest('.gate').classList.toggle('open', isCopied);
});
