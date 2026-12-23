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

<header class="nav docs-top">
    <div class="wrap nav-in">
        <a class="logo" href="{{ $home }}"><img src="{{ asset('img/logo.svg') }}" alt="Aven" width="245" height="52"></a>
        <a class="docs-name" href="{{ App\Support\Docs::url($locale) }}">{{ __('docs.nav') }}</a>
        <button type="button" class="search-open{{ $slug ? '' : ' search-home' }}" data-search-open aria-label="{{ __('docs.search.label') }}" hidden>
            <svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="m10.5 10.5 3 3"/></svg>
            <span>{{ __('docs.search.label') }}</span><kbd>/</kbd>
        </button>
        <nav aria-label="Primary">
            <a href="{{ App\Support\Docs::url($other, $slug) }}" hreflang="{{ $other }}" lang="{{ $other }}">{{ __('site.nav.switch') }}</a>
            <a class="btn btn-ink btn-sm hide-sm" href="{{ $repo }}">{{ __('site.nav.github') }}</a>
        </nav>
    </div>
</header>

@yield('page')

<dialog class="search" data-search data-src="{{ route($locale === 'ko' ? 'docs.ko.search' : 'docs.search') }}" aria-label="{{ __('docs.search.label') }}">
    <input type="search" placeholder="{{ __('docs.search.placeholder') }}" aria-label="{{ __('docs.search.label') }}" autocomplete="off" spellcheck="false">
    <ul></ul>
    <p data-none="{{ __('docs.search.none') }}" data-hint="{{ __('docs.search.hint') }}" role="status"></p>
</dialog>

@include('partials.footer')

<script src="{{ asset('js/site.js') }}?v={{ filemtime(public_path('js/site.js')) }}" defer></script>
<script src="{{ asset('js/docs.js') }}?v={{ filemtime(public_path('js/docs.js')) }}" defer></script>
</body>
</html>
