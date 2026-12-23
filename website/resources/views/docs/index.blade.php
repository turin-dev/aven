@extends('docs.layout')

@section('page')
    @php($start = array_shift($nav))
    <main>
        <section class="docs-hero">
            <div class="wrap">
                <h1>{{ __('docs.hero') }}</h1>
                <div>
                    <p class="lead">{{ $description }}</p>
                    <button type="button" class="search-open search-big" data-search-open hidden>
                        <svg viewBox="0 0 16 16" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="m10.5 10.5 3 3"/></svg>
                        <span>{{ __('docs.search.placeholder') }}</span><kbd>/</kbd>
                    </button>
                </div>
            </div>
        </section>

        <section class="wrap docs-start" aria-label="{{ $start['label'] }}">
            <ol>
                @foreach ($start['pages'] as $page)
                    <li>
                        <a href="{{ App\Support\Docs::url($locale, $page['slug']) }}">
                            <img src="{{ asset("img/docs/{$page['slug']}-{$locale}.webp") }}" alt="" width="640" height="400" decoding="async">
                            <h2>{{ $page['title'] }}</h2>
                            <p>{{ $page['description'] }}</p>
                        </a>
                    </li>
                @endforeach
            </ol>
        </section>

        <div class="wrap docs-groups">
            @foreach ($nav as $group)
                <section>
                    <h2>{{ $group['label'] }}</h2>
                    <ul>
                        @foreach ($group['pages'] as $page)
                            <li>
                                <a href="{{ App\Support\Docs::url($locale, $page['slug']) }}">
                                    <h3>{{ $page['title'] }}@if (! $page['try'])<span class="docs-kind">{{ __('docs.badge.video') }}</span>@endif</h3>
                                    <p>{{ $page['description'] }}</p>
                                </a>
                            </li>
                        @endforeach
                    </ul>
                </section>
            @endforeach
        </div>
    </main>
@endsection
