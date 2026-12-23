<section class="stage video" data-video aria-label="{{ $title }}">
    <div class="stage-rail">
        <p class="stage-kind">{{ __('docs.badge.video') }}</p>
        <h2>{{ $title }}</h2>
        @if ($chapters)
            <ol>
                @foreach ($chapters as $chapter)
                    <li><button type="button" data-seek="{{ $chapter['seconds'] }}"><time>{{ $chapter['time'] }}</time><span>{!! $inline($chapter['text']) !!}</span></button></li>
                @endforeach
            </ol>
        @endif
    </div>
    <video controls playsinline preload="none" width="1280" height="720" poster="{{ $poster }}" src="{{ $src }}" aria-label="{{ $title }}"></video>
</section>
