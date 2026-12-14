@php
    $ko = $locale === 'ko';
    $home = $ko ? route('home.ko') : route('home');
    $docs = $repo.'/blob/main/docs/self-hosting'.($ko ? '.ko' : '').'.md';
    $col = $ko ? 2 : 1; // index of the localized text in config/compare.php cells
    $compare = config('compare');
    $marks = ['yes' => '✓', 'no' => '✕', 'partial' => '◐', 'unknown' => '?'];
@endphp
<!DOCTYPE html>
<html lang="{{ $locale }}">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>{{ __('site.title') }}</title>
    <meta name="description" content="{{ __('site.description') }}">
    <link rel="canonical" href="{{ $home }}">
    <link rel="alternate" hreflang="en" href="{{ route('home') }}">
    <link rel="alternate" hreflang="ko" href="{{ route('home.ko') }}">
    <link rel="alternate" hreflang="x-default" href="{{ route('home') }}">
    <meta property="og:type" content="website">
    <meta property="og:site_name" content="Aven">
    <meta property="og:url" content="{{ $home }}">
    <meta property="og:title" content="{{ __('site.title') }}">
    <meta property="og:description" content="{{ __('site.description') }}">
    <meta property="og:locale" content="{{ $ko ? 'ko_KR' : 'en_US' }}">
    <meta property="og:image" content="{{ asset('img/og-'.$locale.'.png') }}">
    <meta property="og:image:width" content="1200">
    <meta property="og:image:height" content="630">
    <meta name="twitter:card" content="summary_large_image">
    <meta name="theme-color" content="#FBFBF8">
    <script id="discord:component-embed" type="application/json">{!! $discord !!}</script>
    <script type="application/ld+json">{!! $jsonld !!}</script>
    <link rel="alternate" type="text/markdown" href="{{ route('llms.full') }}" title="Aven (Markdown, for AI tools)">
    <link rel="icon" href="{{ asset('img/icon.svg') }}" type="image/svg+xml">
    <link rel="icon" href="{{ asset('img/icon-32.png') }}" sizes="32x32" type="image/png">
    <link rel="icon" href="{{ asset('img/icon-192.png') }}" sizes="192x192" type="image/png">
    <link rel="apple-touch-icon" href="{{ asset('apple-touch-icon.png') }}">
    <link rel="preload" href="{{ asset('fonts/pretendard/PretendardVariable.subset.91.woff2') }}" as="font" type="font/woff2" crossorigin>
    <link rel="stylesheet" href="{{ asset('css/fonts.css') }}?v={{ filemtime(public_path('css/fonts.css')) }}">
    <link rel="stylesheet" href="{{ asset('css/site.css') }}?v={{ filemtime(public_path('css/site.css')) }}">
</head>
<body class="lang-{{ $locale }}">

<header class="nav">
    <div class="wrap nav-in">
        <a class="logo" href="{{ $home }}"><img src="{{ asset('img/logo.svg') }}" alt="Aven" width="245" height="52"></a>
        <nav aria-label="Primary">
            <a class="hide-sm" href="#features">{{ __('site.nav.features') }}</a>
            <a class="hide-sm" href="#compare">{{ __('site.nav.compare') }}</a>
            <a class="hide-sm" href="#install">{{ __('site.nav.install') }}</a>
            <a class="hide-sm" href="{{ $docs }}">{{ __('site.nav.docs') }}</a>
            <a href="{{ $ko ? route('home') : route('home.ko') }}" hreflang="{{ $ko ? 'en' : 'ko' }}" lang="{{ $ko ? 'en' : 'ko' }}">{{ __('site.nav.switch') }}</a>
            <a class="btn btn-ink btn-sm" href="{{ $repo }}">{{ __('site.nav.github') }}</a>
        </nav>
    </div>
</header>

<main>
    {{-- Hero: the pitch, then the real dashboard (public/demo/app: a build of web/ talking to an in-browser example server, see tools/canvas-demo) --}}
    <section class="hero">
        <div class="wrap hero-copy">
            <div>
                <a class="release" href="{{ $repo }}/releases/latest">{{ __('site.hero.release', ['version' => $release]) }}</a>
                <h1>{{ __('site.hero.title') }}</h1>
            </div>
            <div>
                <p class="lead">{{ __('site.hero.lead') }}</p>
                <div class="cmd">
                    <span class="ps" aria-hidden="true">$</span>
                    <code>{{ $install }}</code>
                    <button type="button" data-copy="{{ $install }}" data-done="{{ __('site.hero.copied') }}">{{ __('site.hero.copy') }}</button>
                </div>
                <div class="actions">
                    <a class="btn btn-brand" href="#install">{{ __('site.hero.primary') }}</a>
                    <a class="btn" href="{{ $repo }}">{{ __('site.hero.secondary') }}</a>
                </div>
            </div>
        </div>

        <div class="wrap">
            <div class="demo" data-demo-frame>
                <iframe src="{{ asset('demo/app') }}/?project=prj_demo&amp;env=env_prod&amp;lang={{ $locale }}" title="{{ __('site.canvas.label') }}" allow="clipboard-write"></iframe>
            </div>
            <p class="demo-hint">{{ __('site.canvas.hint') }}</p>
        </div>
    </section>

    {{-- Features: one row each, copy next to the matching dashboard screen (public/img/features, captured by tools/canvas-demo) --}}
    <section id="features" class="features wrap">
        @foreach (__('site.features') as $f)
            <article class="feature">
                <div class="feature-copy">
                    <h2>{{ $f['title'] }}</h2>
                    <p>{{ $f['text'] }}</p>
                    <ul class="ticks">
                        @foreach ($f['points'] as $point)
                            <li>{{ $point }}</li>
                        @endforeach
                    </ul>
                </div>
                @php($size = ['deploy' => [1370, 1120], 'data' => [838, 500], 'network' => [1280, 940], 'servers' => [1644, 940]][$f['key']])
                <figure class="shot shot-{{ $f['key'] }}">
                    <img src="{{ asset('img/features/'.$f['key'].'-'.$locale.'.webp') }}" alt="{{ $f['alt'] }}" width="{{ $size[0] / 2 }}" height="{{ $size[1] / 2 }}" loading="lazy" decoding="async">
                </figure>
            </article>
        @endforeach

        <div class="also">
            <h3>{{ __('site.also.title') }}</h3>
            <ul>
                @foreach (__('site.also.items') as $item)
                    <li>{{ $item }}</li>
                @endforeach
            </ul>
        </div>
    </section>

    {{-- Comparison --}}
    <section id="compare" class="section compare wrap">
        <div class="section-head">
            <h2>{{ __('site.compare.title') }}</h2>
            <p class="sub">{{ __('site.compare.lead') }}</p>
        </div>
        <div class="table-scroll">
            <table>
                <thead>
                    <tr>
                        <th scope="col"><span class="sr">Feature</span></th>
                        @foreach ($compare['products'] as $p)
                            <th scope="col" class="{{ $loop->first ? 'us' : '' }}">{{ $p }}</th>
                        @endforeach
                    </tr>
                </thead>
                <tbody>
                    @foreach ($compare['rows'] as $row)
                        <tr>
                            <th scope="row">{{ $row['label'][$ko ? 1 : 0] }}</th>
                            @foreach ($row['cells'] as $c => $cell)
                                <td class="{{ $c === 0 ? 'us' : '' }}">
                                    <span class="mark m-{{ $cell[0] }}" title="{{ __('site.compare.legend.'.$cell[0]) }}">{{ $marks[$cell[0]] }}<span class="sr">{{ __('site.compare.legend.'.$cell[0]) }}</span></span>
                                    <a href="{{ $cell[3] }}" rel="nofollow">{{ $cell[$col] }}</a>
                                </td>
                            @endforeach
                        </tr>
                    @endforeach
                </tbody>
            </table>
        </div>
        <p class="legend">
            @foreach (__('site.compare.legend') as $k => $label)
                <span><span class="mark m-{{ $k }}">{{ $marks[$k] }}</span>{{ $label }}</span>
            @endforeach
        </p>
        <p class="note">{!! __('site.compare.note', ['date' => $compare['checked'], 'readme' => e($compare['readme'])]) !!}</p>
    </section>

    {{-- Install --}}
    <section id="install" class="section install wrap">
        <div class="section-head">
            <h2>{{ __('site.install.title') }}</h2>
            <p class="sub">{{ __('site.install.lead') }}</p>
        </div>
        <ol class="steps">
            @foreach (__('site.install.steps') as $step)
                <li>
                    <h3>{{ $step['name'] }}</h3>
                    <p>{{ $step['text'] }}</p>
                </li>
            @endforeach
        </ol>
        <div class="cmd cmd-lg">
            <span class="ps" aria-hidden="true">$</span>
            <code>{{ $install }}</code>
            <button type="button" data-copy="{{ $install }}" data-done="{{ __('site.hero.copied') }}">{{ __('site.hero.copy') }}</button>
        </div>
        <div class="term-wrap">
            <p class="term-label">{{ __('site.install.transcript') }}</p>
            <pre class="term" data-term><code>@foreach (config('site.transcript') as [$kind, $line])<span class="t-{{ $kind }}">@if ($kind === 'cmd')<span class="t-ps">~/aven-site $ </span>@endif{{ $line }}
</span>@endforeach</code></pre>
        </div>
        <p class="guide"><a href="{{ $docs }}">{{ __('site.install.guide') }}</a></p>
    </section>

    {{-- FAQ --}}
    <section class="section faq wrap">
        <h2>{{ __('site.faq.title') }}</h2>
        <div class="faq-list">
            @foreach (__('site.faq.items') as $item)
                <details>
                    <summary>{{ $item['q'] }}</summary>
                    <p>{{ $item['a'] }}</p>
                </details>
            @endforeach
        </div>
    </section>

    <section class="cta">
        <div class="wrap cta-in">
            <div>
                <h2>{{ __('site.cta.title') }}</h2>
                <p>{{ __('site.cta.text') }}</p>
            </div>
            <div class="cmd">
                <span class="ps" aria-hidden="true">$</span>
                <code>{{ $install }}</code>
                <button type="button" data-copy="{{ $install }}" data-done="{{ __('site.hero.copied') }}">{{ __('site.hero.copy') }}</button>
            </div>
        </div>
    </section>
</main>

<footer class="foot">
    <div class="wrap foot-in">
        <div>
            <img class="foot-logo" src="{{ asset('img/logo-dark.svg') }}" alt="Aven" width="208" height="44" loading="lazy">
            <p>{{ __('site.footer.line') }}</p>
        </div>
        <nav aria-label="Footer">
            <a href="{{ $repo }}">{{ __('site.footer.source') }}</a>
            <a href="{{ $repo }}/releases">{{ __('site.footer.releases') }}</a>
            <a href="{{ $docs }}">{{ __('site.nav.docs') }}</a>
            <a href="{{ $repo }}/blob/main/SECURITY.md">{{ __('site.footer.security') }}</a>
        </nav>
    </div>
</footer>

<script src="{{ asset('js/site.js') }}?v={{ filemtime(public_path('js/site.js')) }}" defer></script>
</body>
</html>
