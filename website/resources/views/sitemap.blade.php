{!! '<'.'?xml version="1.0" encoding="UTF-8"?'.'>' !!}
{!! '<'.'?xml-stylesheet type="text/xsl" href="/sitemap.xsl"?'.'>' !!}
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">
@foreach ($pages as $page)
@foreach (['en', 'ko'] as $locale)
    <url>
        <loc>{{ $page[$locale] }}</loc>
        <lastmod>{{ date('Y-m-d', $page['lastmod']) }}</lastmod>
        <xhtml:link rel="alternate" hreflang="en" href="{{ $page['en'] }}"/>
        <xhtml:link rel="alternate" hreflang="ko" href="{{ $page['ko'] }}"/>
        <xhtml:link rel="alternate" hreflang="x-default" href="{{ $page['en'] }}"/>
    </url>
@endforeach
@endforeach
</urlset>
