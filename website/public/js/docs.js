// The "try" blocks: steps that tick themselves off as the reader does them in the example dashboard. The dashboard is
// a same-origin frame (public/demo/app) whose server runs in the page as __avenDemo, see tools/canvas-demo.
document.querySelectorAll('[data-try]').forEach((block) => {
    const steps = [...block.querySelectorAll('li')];
    const holder = block.querySelector('.try-frame');
    const status = block.querySelector('.try-done');
    const tools = block.querySelector('.try-tools');
    let frame, started, timer;

    const done = (li) => li.classList.contains('done');
    const current = () => steps.find((li) => !done(li));
    const mark = (li, value = true) => {
        li.classList.toggle('done', value);
        li.querySelector('.try-check').setAttribute('aria-pressed', value);
        steps.forEach((s) => s.classList.toggle('now', !!frame && s === current()));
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

    // The dashboard needs a desktop width for its panels. In a narrower column it is drawn at 1120px and scaled down;
    // phones get its phone layout.
    const fit = () => {
        const { clientWidth: width, clientHeight: height } = holder;
        const scale = width >= 640 ? Math.min(1, width / 1120) : 1;
        frame.style.cssText = `width:${width / scale}px;height:${height / scale}px;transform:scale(${scale})`;
    };
    new ResizeObserver(() => frame && fit()).observe(holder);

    const start = () => {
        clearInterval(timer);
        frame = document.createElement('iframe');
        frame.title = holder.dataset.title;
        frame.allow = 'clipboard-write';
        frame.src = block.dataset.src;
        holder.replaceChildren(frame);
        holder.classList.add('on');
        fit();
        tools.hidden = false;
        started = Date.now();
        steps.forEach((li) => mark(li, false));
        timer = setInterval(watch, 200);
    };
    block.querySelector('[data-try-start]').addEventListener('click', start);
    block.querySelector('[data-try-reset]').addEventListener('click', start);
    const expand = block.querySelector('[data-try-expand]');
    if (block.requestFullscreen) {
        expand.addEventListener('click', () => (document.fullscreenElement ? document.exitFullscreen() : block.requestFullscreen()));
    } else expand.hidden = true;
    steps.forEach((li) => li.querySelector('.try-check').addEventListener('click', () => mark(li, !done(li))));
});

// Video chapters.
document.querySelectorAll('[data-seek]').forEach((button) => {
    button.addEventListener('click', () => {
        const video = button.closest('[data-video]').querySelector('video');
        const seek = () => { video.currentTime = Number(button.dataset.seek); };
        if (video.readyState) seek();
        else video.addEventListener('loadedmetadata', seek, { once: true });
        video.play();
    });
});

// The page list is a sidebar on wide screens and folds into a menu on narrow ones.
const narrow = matchMedia('(max-width: 900px)');
const fold = () => { document.querySelector('[data-docs-nav]').open = !narrow.matches; };
narrow.addEventListener('change', fold);
fold();
