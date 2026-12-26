<!doctype html>
<html lang="ko">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <meta name="robots" content="noindex, nofollow">
    <title>@yield('title') · Aven admin</title>
    <link rel="icon" href="/img/icon.svg" type="image/svg+xml">
    <link rel="stylesheet" href="/css/fonts.css">
    <link rel="stylesheet" href="/css/admin.css?v={{ filemtime(public_path('css/admin.css')) }}">
</head>
<body>
<header class="top">
    <div class="wrap">
        <a class="logo" href="{{ route('admin.index') }}" aria-label="Aven admin 처음으로">
            <img class="light" src="/img/logo.svg" alt="Aven">
            <img class="dark" src="/img/logo-dark.svg" alt="Aven">
        </a>
        <span class="tag">admin</span>
        @if (config('site.admin_auth') === 'turin')
            <form action="{{ route('admin.logout') }}" method="post">@csrf<button class="btn" type="submit">로그아웃</button></form>
        @endif
    </div>
</header>
<main class="wrap">
    @yield('content')
</main>
</body>
</html>
