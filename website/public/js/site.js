const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

// Copy buttons.
document.querySelectorAll('[data-copy]').forEach((button) => {
    const label = button.textContent;
    button.addEventListener('click', async () => {
        try {
            await navigator.clipboard.writeText(button.dataset.copy);
            button.textContent = button.dataset.done;
            setTimeout(() => { button.textContent = label; }, 1600);
        } catch {
            getSelection().selectAllChildren(button.parentElement.querySelector('code'));
        }
    });
});

// Nav border once the page scrolls.
const nav = document.querySelector('.nav');
addEventListener('scroll', () => nav.classList.toggle('scrolled', scrollY > 8), { passive: true });

// Deploy transcript: replay once when it comes into view, with the real pauses compressed.
(() => {
    const term = document.querySelector('[data-term]');
    if (!term || reduced || !('IntersectionObserver' in window)) return;
    const lines = [...term.querySelectorAll('code > span')];
    const delays = { cmd: 500, out: 160, phase: 420, dim: 110, ok: 520 };
    term.classList.add('playing');
    const io = new IntersectionObserver(([e]) => {
        if (!e.isIntersecting) return;
        io.disconnect();
        let t = 300;
        lines.forEach((line) => {
            t += delays[line.className.replace('t-', '')] ?? 150;
            setTimeout(() => line.classList.add('shown'), t);
        });
        setTimeout(() => term.classList.remove('playing'), t + 50);
    }, { threshold: 0.6 });
    io.observe(term);
})();
