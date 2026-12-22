@extends('docs.layout')

@section('content')
    <article class="docs-body">
        <h1>{{ $title }}</h1>
        <p class="docs-lead">{{ $description }}</p>
        {!! $html !!}
    </article>
    <p class="docs-source">
        <a href="{{ App\Http\Controllers\SiteController::REPO }}/edit/preview/website/docs/{{ $locale }}/{{ $slug }}.md">{{ __('docs.edit') }}</a>
        <a href="{{ App\Support\Docs::url($locale, $slug) }}.md">{{ __('docs.markdown') }}</a>
    </p>
    <nav class="docs-pager">
        @if ($previous)
            <a href="{{ App\Support\Docs::url($locale, $previous['slug']) }}" rel="prev"><span>{{ __('docs.previous') }}</span>{{ $previous['title'] }}</a>
        @endif
        @if ($next)
            <a class="next" href="{{ App\Support\Docs::url($locale, $next['slug']) }}" rel="next"><span>{{ __('docs.next') }}</span>{{ $next['title'] }}</a>
        @endif
    </nav>
@endsection
