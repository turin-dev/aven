<figure class="video" data-video>
    <figcaption><span class="docs-badge">{{ __('docs.badge.video') }}</span> {{ $title }}</figcaption>
    <video controls playsinline preload="none" width="1280" height="720" poster="{{ $poster }}" src="{{ $src }}" aria-label="{{ $title }}"></video>
    @if ($chapters)
        <ol>
            @foreach ($chapters as $chapter)
                <li><button type="button" data-seek="{{ $chapter['seconds'] }}">{{ $chapter['time'] }}</button> <span>{!! $inline($chapter['text']) !!}</span></li>
            @endforeach
        </ol>
    @endif
</figure>
