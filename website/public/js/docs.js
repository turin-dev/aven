// The "try" blocks: steps that tick themselves off as the reader does them in the example dashboard. The dashboard is
// a same-origin frame (public/demo/app) whose server runs in the page as __avenDemo, see tools/canvas-demo.
document.querySelectorAll('[data-try]').forEach((block) => {
    const steps = [...block.querySelectorAll('li')];
    const holder = block.querySelector('.try-frame');
    const cover = block.querySelector('.try-cover');
    const status = block.querySelector('.try-done');
    const tools = block.querySelector('.try-tools');
    let frame, started, timer;

    const done = (li) => li.classList.contains('done');
    const current = () => steps.find((li) => !done(li));
    const mark = (li, value = true) => {
        li.classList.toggle('done', value);
        li.querySelector('.try-check').setAttribute('aria-pressed', value);
        steps.forEach((s) => s.classList.toggle('now', !!started && s === current()));
        status.textContent = current() ? '' : status.dataset.text;
    };
    const rule = (li) => li.dataset.done.split(' ');

    // "open tab=variables" or "open /logs/": the address of the dashboard.
    const isOpen = (parts) => {
        const { pathname, searchParams } = new URL(frame.contentWindow.location.href);
        return parts.every((part) => {
            if (part.startsWith('/')) return pathname === new URL(block.dataset.src).pathname.replace(/\/demo\/app\/.*/, '/demo/app') + part;
            const [key, value] = part.split('=');
            return searchParams.get(key) === value;
        });
    };
    // "call POST /domains": a request the dashboard made. * stands for one path segment; a rule with ? also compares the query.
    const isCall = ([method, path], request) => method === request.method
        && new RegExp(path.replace(/[.+?^$()|[\]\\{}]/g, '\\$&').replaceAll('*', '[^/]+') + '$').test(request.path + (path.includes('?') ? request.query : ''));
    // "live": a deployment started here has gone live.
    const isLive = () => [...frame.contentWindow.__avenDemo.state.deployments.values()].flat()
        .some((d) => d.status === 'live' && Date.parse(d.created_at) >= started);

    const watch = () => {
        const demo = frame.contentWindow.__avenDemo;
        if (demo && !demo.watched) {
            demo.watched = true;
            const handle = demo.handle;
            demo.handle = async (method, url, ...rest) => {
                const answer = await handle.call(demo, method, url, ...rest);
                if (answer.status >= 400) return answer; // the dashboard shows the error and the step stays open
                const { pathname, search } = new URL(url, location.href);
                const request = { method, path: pathname.replace(/\/$/, ''), query: search };
                const hit = steps.find((li) => !done(li) && rule(li)[0] === 'call' && isCall(rule(li).slice(1), request));
                // Steps without a rule, such as filling in a form, are done when a later one is.
                if (hit) steps.slice(0, steps.indexOf(hit) + 1).forEach((li) => mark(li));
                return answer;
            };
        }
        const li = current();
        if (!li || !demo) return;
        const [kind, ...parts] = rule(li);
        if ((kind === 'open' && isOpen(parts)) || (kind === 'live' && isLive())) mark(li);
    };

    // The dashboard needs a desktop width for its panels. In a narrower column it is drawn at 1080px and scaled down;
    // phones get its phone layout.
    const fit = () => {
        const { clientWidth: width, clientHeight: height } = holder;
        const scale = width >= 600 ? Math.min(1, width / 1080) : 1;
        frame.style.cssText = `width:${width / scale}px;height:${height / scale}px;transform:scale(${scale})`;
    };
    new ResizeObserver(() => frame && fit()).observe(holder);

    // The dashboard shows behind the start button, so readers see what they are about to use.
    const load = () => {
        frame?.remove();
        frame = document.createElement('iframe');
        frame.title = holder.dataset.title;
        frame.allow = 'clipboard-write';
        frame.src = block.dataset.src;
        frame.inert = !started;
        holder.prepend(frame);
        fit();
    };
    const near = new IntersectionObserver(([entry]) => {
        if (!entry.isIntersecting) return;
        near.disconnect();
        if (!frame) load();
    }, { rootMargin: '300px' });
    near.observe(holder);

    const start = () => {
        clearInterval(timer);
        started = Date.now();
        cover.hidden = true;
        tools.hidden = false;
        steps.forEach((li) => mark(li, false));
        frame.inert = false;
        frame.focus({ preventScroll: true });
        timer = setInterval(watch, 200);
    };
    block.querySelector('[data-try-start]').addEventListener('click', () => { if (!frame) load(); start(); });
    block.querySelector('[data-try-reset]').addEventListener('click', () => { load(); start(); });
    const expand = block.querySelector('[data-try-expand]');
    if (block.requestFullscreen) {
        expand.addEventListener('click', () => (document.fullscreenElement ? document.exitFullscreen() : block.requestFullscreen()));
    } else expand.hidden = true;
    steps.forEach((li) => li.querySelector('.try-check').addEventListener('click', () => mark(li, !done(li))));
});

// Video chapters: jump to one, and show which one is playing.
document.querySelectorAll('[data-video]').forEach((block) => {
    const video = block.querySelector('video');
    const chapters = [...block.querySelectorAll('[data-seek]')];
    chapters.forEach((button) => button.addEventListener('click', () => {
        const seek = () => { video.currentTime = Number(button.dataset.seek); };
        if (video.readyState) seek();
        else video.addEventListener('loadedmetadata', seek, { once: true });
        video.play();
    }));
    video.addEventListener('timeupdate', () => {
        const playing = chapters.findLast((c) => Number(c.dataset.seek) <= video.currentTime + 0.05);
        chapters.forEach((c) => c.classList.toggle('now', c === playing));
    });
});

// The page list is a sidebar on wide screens and folds into a menu on narrow ones.
(() => {
    const nav = document.querySelector('[data-docs-nav]');
    if (!nav) return;
    const narrow = matchMedia('(max-width: 900px)');
    const fold = () => { nav.open = !narrow.matches; };
    narrow.addEventListener('change', fold);
    fold();
    const here = nav.querySelector('[aria-current]');
    if (here && here.offsetTop > nav.clientHeight - 80) nav.scrollTop = here.offsetTop - nav.clientHeight / 2;
})();

// "On this page": mark the section being read.
(() => {
    const toc = document.querySelector('[data-toc]');
    if (!toc) return;
    const links = [...toc.querySelectorAll('a')];
    const heads = links.map((a) => document.getElementById(decodeURIComponent(a.hash.slice(1))));
    const update = () => {
        const at = Math.max(0, heads.findLastIndex((h) => h && h.getBoundingClientRect().top < 140));
        links.forEach((a, i) => a.classList.toggle('now', i === at));
    };
    addEventListener('scroll', update, { passive: true });
    update();
})();

// Search over titles, headings and text. The index loads when the reader first opens it.
(() => {
    const dialog = document.querySelector('[data-search]');
    const input = dialog.querySelector('input');
    const list = dialog.querySelector('ul');
    const note = dialog.querySelector('p');
    let pages, at = 0;

    const highlight = (text, words) => {
        const span = document.createElement('span');
        const pattern = new RegExp('(' + words.map((w) => w.replace(/[.*+?^$()|[\]\\{}]/g, '\\$&')).join('|') + ')', 'gi');
        text.split(pattern).forEach((part, i) => {
            if (!part) return;
            const node = i % 2 ? document.createElement('mark') : document.createTextNode(part);
            if (i % 2) node.textContent = part;
            span.append(node);
        });
        return span;
    };
    const find = (words) => {
        const has = (text) => words.every((w) => text.toLowerCase().includes(w));
        const hits = [];
        for (const page of pages) {
            if (has(page.title)) hits.push({ rank: 0, url: page.url, title: page.title, text: page.description });
            for (const s of page.sections) {
                if (s.heading && has(s.heading)) hits.push({ rank: 1, url: page.url + '#' + s.id, title: page.title, text: s.heading });
                else if (has(s.text)) {
                    const from = Math.max(0, s.text.toLowerCase().indexOf(words[0]) - 24);
                    hits.push({ rank: 2, url: page.url + (s.id ? '#' + s.id : ''), title: page.title, text: (from ? '…' : '') + s.text.slice(from, from + 110) });
                }
            }
        }
        return hits.sort((a, b) => a.rank - b.rank).slice(0, 12);
    };
    const choose = (i) => {
        const links = [...list.querySelectorAll('a')];
        at = (i + links.length) % (links.length || 1);
        links.forEach((a, n) => a.classList.toggle('now', n === at));
        links[at]?.scrollIntoView({ block: 'nearest' });
    };
    const show = () => {
        const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
        const hits = pages && words.length ? find(words) : [];
        list.replaceChildren(...hits.map((hit) => {
            const li = document.createElement('li');
            const a = document.createElement('a');
            a.href = hit.url;
            const title = document.createElement('b');
            title.append(highlight(hit.title, words));
            a.append(title, highlight(hit.text, words));
            li.append(a);
            return li;
        }));
        note.textContent = words.length ? (pages && !hits.length ? note.dataset.none : '') : note.dataset.hint;
        choose(0);
    };
    const open = async () => {
        if (dialog.open) return;
        dialog.showModal();
        input.select();
        show();
        pages ??= await fetch(dialog.dataset.src).then((r) => r.json());
        show();
    };
    input.addEventListener('input', show);
    input.addEventListener('keydown', (e) => {
        if (e.isComposing) return; // Enter that finishes a Hangul syllable
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); choose(at + (e.key === 'ArrowDown' ? 1 : -1)); }
        if (e.key === 'Enter') { e.preventDefault(); list.querySelector('a.now')?.click(); }
    });
    dialog.addEventListener('click', (e) => { if (e.target === dialog || e.target.closest('a')) dialog.close(); });
    addEventListener('keydown', (e) => {
        const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName) || e.target.isContentEditable;
        if ((e.key === '/' && !typing) || (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey))) { e.preventDefault(); open(); }
    });
    document.querySelectorAll('[data-search-open]').forEach((b) => { b.hidden = false; b.addEventListener('click', open); });
})();
