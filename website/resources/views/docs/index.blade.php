@extends('docs.layout')

@section('content')
    <h1>{{ $title }}</h1>
    <p class="docs-lead">{{ $description }}</p>
    @foreach ($nav as $group)
        <section class="docs-group">
            <h2>{{ $group['label'] }}</h2>
            <ul>
                @foreach ($group['pages'] as $page)
                    <li>
                        <a href="{{ App\Support\Docs::url($locale, $page['slug']) }}">{{ $page['title'] }}</a>
                        <span class="docs-badge">{{ __('docs.badge.'.(preg_match('/^```try /m', $page['body']) ? 'try' : 'video')) }}</span>
                        <p>{{ $page['description'] }}</p>
                    </li>
                @endforeach
            </ul>
        </section>
    @endforeach
@endsection
