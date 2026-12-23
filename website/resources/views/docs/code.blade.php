<div class="code"><pre><code>@if ($shell)@foreach (explode("\n", $code) as $line)<span class="line">{{ $line }}</span>
@endforeach
@else{{ $code }}@endif</code></pre><button type="button" data-copy="{{ $code }}" data-done="{{ __('docs.copied') }}">{{ __('docs.copy') }}</button></div>
