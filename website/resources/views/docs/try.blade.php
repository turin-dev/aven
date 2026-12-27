<section class="stage try" data-try data-src="{{ asset('demo/app') }}{{ $start }}{{ str_contains($start, '?') ? '&' : '?' }}lang={{ $locale }}" aria-label="{{ $title }}">
    <div class="stage-rail">
        <p class="stage-kind">{{ __('docs.badge.try') }}</p>
        <h2>{{ $title }}</h2>
        <ol>
            @foreach ($steps as $step)
                <li data-done="{{ $step['done'] }}"><button type="button" class="try-check" aria-pressed="false" aria-label="{{ __('docs.try.mark') }} {{ $loop->iteration }}"></button><span>{!! $inline($step['text']) !!}</span></li>
            @endforeach
        </ol>
        <p class="try-done" role="status" data-text="{{ __('docs.try.done') }}"></p>
        <div class="try-tools" hidden>
            <button type="button" data-try-reset>{{ __('docs.try.reset') }}</button>
            <button type="button" data-try-expand>{{ __('docs.try.expand') }}</button>
        </div>
    </div>
    <div class="try-frame" data-title="{{ __('docs.try.frame') }}">
        <div class="try-cover">
            <button type="button" class="btn" data-try-start>{{ __('docs.try.start') }}</button>
            <p>{{ __('docs.try.note') }}</p>
        </div>
    </div>
</section>
