<footer class="foot">
    <div class="wrap foot-in">
        <div>
            <img class="foot-logo" src="{{ asset('img/logo-dark.svg') }}" alt="Aven" width="208" height="44" loading="lazy">
            <p>{{ __('site.footer.line') }}</p>
        </div>
        <nav aria-label="Footer">
            <a href="{{ $repo }}">{{ __('site.footer.source') }}</a>
            <a href="{{ $repo }}/releases">{{ __('site.footer.releases') }}</a>
            <a href="{{ App\Support\Docs::url($locale) }}">{{ __('site.nav.docs') }}</a>
            <a href="{{ $repo }}/blob/main/SECURITY.md">{{ __('site.footer.security') }}</a>
        </nav>
    </div>
</footer>
