@extends('docs.layout')

@section('page')
<div class="wrap docs-grid">
    <details class="docs-nav" data-docs-nav open>
        <summary>{{ $title }}</summary>
        <nav aria-label="{{ __('docs.menu') }}">
            @foreach ($nav as $group)
                <h2>{{ $group['label'] }}</h2>
                @foreach ($group['pages'] as $page)
                    <a href="{{ App\Support\Docs::url($locale, $page['slug']) }}" @if ($slug === $page['slug']) aria-current="page" @endif>{{ $page['title'] }}</a>
                @endforeach
            @endforeach
        </nav>
    </details>

    <main>
        <header class="docs-head">
            <h1>{{ $title }}</h1>
            <div class="docs-text">{!! $intro !!}</div>
        </header>

        {!! $media !!}

        <div class="docs-cols">
            <article class="docs-text">
                {!! $html !!}
                <p class="docs-source">
                    <a href="{{ App\Http\Controllers\SiteController::REPO }}/edit/preview/website/docs/{{ $locale }}/{{ $slug }}.md">{{ __('docs.edit') }}</a>
                    <a href="{{ App\Support\Docs::url($locale, $slug) }}.md">{{ __('docs.markdown') }}</a>
                </p>
            </article>
            @if (count($toc) > 1)
                <nav class="docs-toc" data-toc aria-label="{{ __('docs.toc') }}">
                    <h2>{{ __('docs.toc') }}</h2>
                    @foreach ($toc as [$id, $text])
                        <a href="#{{ $id }}">{{ $text }}</a>
                    @endforeach
                </nav>
            @endif
        </div>

        <nav class="docs-pager" aria-label="{{ __('docs.next') }}">
            @if ($previous)
                <a href="{{ App\Support\Docs::url($locale, $previous['slug']) }}" rel="prev"><span>{{ __('docs.previous') }}</span><b>{{ $previous['title'] }}</b></a>
            @endif
            @if ($next)
                <a class="next" href="{{ App\Support\Docs::url($locale, $next['slug']) }}" rel="next"><span>{{ __('docs.next') }}</span><b>{{ $next['title'] }}</b><small>{{ $next['description'] }}</small></a>
            @endif
        </nav>
    </main>
</div>
@endsection
