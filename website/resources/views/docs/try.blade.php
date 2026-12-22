<section class="try" data-try data-src="{{ asset('demo/app') }}{{ $start }}{{ str_contains($start, '?') ? '&' : '?' }}lang={{ $locale }}">
    <header>
        <span class="docs-badge">{{ __('docs.badge.try') }}</span>
        <h2>{{ $title }}</h2>
        <div class="try-tools" hidden>
            <button type="button" data-try-reset>{{ __('docs.try.reset') }}</button>
            <button type="button" data-try-expand>{{ __('docs.try.expand') }}</button>
        </div>
    </header>
    <ol>
        @foreach ($steps as $step)
            <li data-done="{{ $step['done'] }}"><button type="button" class="try-check" aria-pressed="false" aria-label="{{ __('docs.try.mark') }} {{ $loop->iteration }}"></button><span>{!! $inline($step['text']) !!}</span></li>
        @endforeach
    </ol>
    <p class="try-done" role="status" data-text="{{ __('docs.try.done') }}"></p>
    <div class="try-frame" data-title="{{ __('docs.try.frame') }}">
        <button type="button" class="btn btn-brand" data-try-start>{{ __('docs.try.start') }}</button>
        <p>{{ __('docs.try.note') }}</p>
    </div>
</section>
