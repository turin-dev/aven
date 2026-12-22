@php
    $repo = App\Http\Controllers\SiteController::REPO;
    $home = $locale === 'ko' ? route('home.ko') : route('home');
    $other = $locale === 'ko' ? 'en' : 'ko';
    $url = App\Support\Docs::url($locale, $slug);
@endphp
<!DOCTYPE html>
<html lang="{{ $locale }}">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>{{ $slug ? $title.' · '.__('docs.title') : $title }}</title>
    <meta name="description" content="{{ $description }}">
    <link rel="canonical" href="{{ $url }}">
    <link rel="alternate" hreflang="en" href="{{ App\Support\Docs::url('en', $slug) }}">
    <link rel="alternate" hreflang="ko" href="{{ App\Support\Docs::url('ko', $slug) }}">
    <link rel="alternate" hreflang="x-default" href="{{ App\Support\Docs::url('en', $slug) }}">
    @if ($slug)
        <link rel="alternate" type="text/markdown" href="{{ $url }}.md">
    @endif
    <meta property="og:type" content="{{ $slug ? 'article' : 'website' }}">
    <meta property="og:site_name" content="Aven">
    <meta property="og:url" content="{{ $url }}">
    <meta property="og:title" content="{{ $title }}">
    <meta property="og:description" content="{{ $description }}">
    <meta property="og:image" content="{{ asset('img/og-'.$locale.'.png') }}">
    <meta name="twitter:card" content="summary_large_image">
    <meta name="theme-color" content="#FBFBF8">
    <link rel="icon" href="{{ asset('img/icon.svg') }}" type="image/svg+xml">
    <link rel="icon" href="{{ asset('img/icon-32.png') }}" sizes="32x32" type="image/png">
    <link rel="apple-touch-icon" href="{{ asset('apple-touch-icon.png') }}">
    @foreach (['fonts', 'site', 'docs'] as $css)
        <link rel="stylesheet" href="{{ asset("css/{$css}.css") }}?v={{ filemtime(public_path("css/{$css}.css")) }}">
    @endforeach
</head>
<body class="lang-{{ $locale }} docs">

<header class="nav">
    <div class="wrap nav-in">
        <a class="logo" href="{{ $home }}"><img src="{{ asset('img/logo.svg') }}" alt="Aven" width="245" height="52"></a>
        <nav aria-label="Primary">
            <a class="hide-sm" href="{{ App\Support\Docs::url($locale) }}">{{ __('docs.nav') }}</a>
            <a href="{{ App\Support\Docs::url($other, $slug) }}" hreflang="{{ $other }}" lang="{{ $other }}">{{ __('site.nav.switch') }}</a>
            <a class="btn btn-ink btn-sm" href="{{ $repo }}">{{ __('site.nav.github') }}</a>
        </nav>
    </div>
</header>

<div class="wrap docs-grid">
    <details class="docs-nav" data-docs-nav open>
        <summary>{{ __('docs.menu') }}</summary>
        <nav aria-label="{{ __('docs.menu') }}">
            <a href="{{ App\Support\Docs::url($locale) }}" @if (! $slug) aria-current="page" @endif>{{ __('docs.home') }}</a>
            @foreach ($nav as $group)
                <h2>{{ $group['label'] }}</h2>
                @foreach ($group['pages'] as $page)
                    <a href="{{ App\Support\Docs::url($locale, $page['slug']) }}" @if ($slug === $page['slug']) aria-current="page" @endif>{{ $page['title'] }}</a>
                @endforeach
            @endforeach
        </nav>
    </details>
    <main class="docs-main">
        @yield('content')
    </main>
</div>

@include('partials.footer')

<script src="{{ asset('js/site.js') }}?v={{ filemtime(public_path('js/site.js')) }}" defer></script>
<script src="{{ asset('js/docs.js') }}?v={{ filemtime(public_path('js/docs.js')) }}" defer></script>
</body>
</html>
