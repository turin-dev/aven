<!doctype html>
<html lang="ko">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <meta name="robots" content="noindex, nofollow">
    <title>@yield('title') · Aven admin</title>
    <link rel="stylesheet" href="/css/fonts.css">
    <style>
        :root {
            --ink: #0F1217; --text: #23272F; --muted: #5E6573; --line: #DDE2EA;
            --steel: #EEF1F5; --paper: #FFFFFF; --blue-ink: #0A64D6; --blue-soft: #EAF3FF;
            --red: #C2283B; --red-soft: #FDECEE;
        }
        * { box-sizing: border-box; }
        body { margin: 0; background: var(--steel); color: var(--text); font: 15px/1.5 'Pretendard Variable', system-ui, sans-serif; }
        a { color: var(--blue-ink); text-decoration: none; }
        a:hover { text-decoration: underline; }
        header { background: var(--ink); color: #fff; }
        header div, main { max-width: 1200px; margin: 0 auto; padding: 0 24px; }
        header div { display: flex; align-items: center; gap: 24px; height: 56px; }
        header a { color: #fff; font-weight: 700; }
        header form { margin-left: auto; }
        header button { background: transparent; border: 1px solid #777; color: #fff; padding: 5px 10px; border-radius: 5px; cursor: pointer; }
        main { padding-top: 24px; padding-bottom: 48px; }
        h1 { font-size: 22px; color: var(--ink); margin: 0 0 16px; }
        h2 { font-size: 13px; font-weight: 600; color: var(--muted); margin: 0 0 8px; }
        code, pre, .mono { font-family: 'JetBrains Mono', ui-monospace, monospace; font-size: 13px; }
        .panel { background: var(--paper); border: 1px solid var(--line); border-radius: 8px; padding: 16px; }
        .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 16px; margin-bottom: 24px; }
        .counts { list-style: none; margin: 0; padding: 0; }
        .counts li { display: flex; justify-content: space-between; gap: 8px; padding: 3px 0; }
        .counts li span:last-child { color: var(--muted); font-variant-numeric: tabular-nums; }
        .filters { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 16px; }
        .chip { background: var(--blue-soft); color: var(--blue-ink); border-radius: 999px; padding: 2px 10px; font-size: 13px; }
        table { width: 100%; border-collapse: collapse; background: var(--paper); border: 1px solid var(--line); border-radius: 8px; overflow: hidden; }
        th, td { text-align: left; padding: 8px 12px; border-bottom: 1px solid var(--line); vertical-align: top; }
        th { font-size: 13px; font-weight: 600; color: var(--muted); background: #F7F8FA; }
        tr:last-child td { border-bottom: 0; }
        .cause { color: var(--red); }
        .empty { color: var(--muted); padding: 32px; text-align: center; }
        .pager { display: flex; gap: 16px; align-items: center; margin-top: 16px; color: var(--muted); }
        dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 24px; margin: 0; }
        dt { color: var(--muted); }
        dd { margin: 0; }
        .error { background: var(--red-soft); color: var(--red); border-radius: 8px; padding: 12px 16px; margin: 16px 0; }
        pre { background: var(--ink); color: #E6E9EF; border-radius: 8px; padding: 16px; overflow-x: auto; white-space: pre-wrap; word-break: break-all; margin: 0; }
        pre span { display: block; min-height: 1.5em; }
        pre .section { color: #7FB6FF; }
        .actions { display: flex; gap: 16px; margin: 16px 0; }
    </style>
</head>
<body>
<header><div><a href="{{ route('admin.index') }}">Aven admin</a><span>설치 실패 보고서</span>@if (config('site.admin_auth') === 'turin')<form action="{{ route('admin.logout') }}" method="post">@csrf<button type="submit">로그아웃</button></form>@endif</div></header>
<main>
    @yield('content')
</main>
</body>
</html>
