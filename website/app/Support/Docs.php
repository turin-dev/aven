<?php

namespace App\Support;

/**
 * The documentation: one Markdown file per page in docs/<locale>/, ordered by config/docs.php.
 * A file starts with a title and a description between two --- lines. docs/README.md has the format.
 */
class Docs
{
    /** @return list<string> page slugs in reading order */
    public static function slugs(): array
    {
        return array_merge(...array_values(config('docs.groups')));
    }

    public static function path(string $locale, string $slug): string
    {
        return base_path("docs/{$locale}/{$slug}.md");
    }

    public static function url(string $locale, ?string $slug = null): string
    {
        $prefix = $locale === 'ko' ? 'docs.ko' : 'docs';

        return $slug === null ? route($prefix) : route($prefix.'.show', $slug);
    }

    /** @return array{slug: string, title: string, description: string, body: string, try: bool} */
    public static function page(string $locale, string $slug): array
    {
        $source = str_replace("\r\n", "\n", (string) file_get_contents(self::path($locale, $slug)));
        if (! preg_match('/\A---\n(.*?)\n---\n(.*)\z/s', $source, $m)) {
            throw new \UnexpectedValueException("docs/{$locale}/{$slug}.md must start with a title and a description between --- lines");
        }

        $meta = [];
        foreach (explode("\n", $m[1]) as $line) {
            [$key, $value] = array_pad(explode(':', $line, 2), 2, '');
            $meta[trim($key)] = trim($value);
        }

        return ['slug' => $slug, 'title' => $meta['title'] ?? '', 'description' => $meta['description'] ?? '', 'body' => ltrim($m[2]), 'try' => (bool) preg_match('/^```try /m', $m[2])];
    }

    /**
     * A page's Markdown in three parts: the introduction, the first exercise or video, and the rest.
     *
     * @return array{string, string, string}
     */
    public static function parts(string $body): array
    {
        if (! preg_match('/^```(?:try|video) .*?^```$/ms', $body, $m, PREG_OFFSET_CAPTURE)) {
            return [$body, '', ''];
        }
        [$media, $at] = $m[0];

        return [substr($body, 0, $at), $media, substr($body, $at + strlen($media))];
    }

    /**
     * What the search box looks through: each page's text, split at its headings.
     *
     * @return list<array{url: string, title: string, description: string, sections: list<array{id: string, heading: string, text: string}>}>
     */
    public static function searchIndex(string $locale): array
    {
        $markdown = new DocsMarkdown($locale);
        $text = fn (string $html) => trim(preg_replace('/\s+/u', ' ', html_entity_decode(strip_tags(preg_replace(['/<button.*?<\/button>/s', '/<\/(?:p|li|td|th|h\d|pre)>/'], ['', ' '], $html)), ENT_QUOTES | ENT_HTML5)));

        return array_map(function (string $slug) use ($locale, $markdown, $text) {
            $page = self::page($locale, $slug);
            [$intro, , $rest] = self::parts($page['body']);
            $parts = preg_split('/(?=<h[23] id=)/', $markdown->html($rest));
            // Text between the exercise and the first heading has no anchor of its own, like the introduction.
            $lead = str_starts_with($parts[0], '<h') ? '' : array_shift($parts);
            $sections = [['id' => '', 'heading' => '', 'text' => $text($markdown->html($intro).$lead)]];
            foreach ($parts as $part) {
                if (preg_match('/^<h[23] id="([^"]+)">(.*?)<a /s', $part, $m)) {
                    $sections[] = ['id' => $m[1], 'heading' => $text($m[2]), 'text' => $text(preg_replace('/^.*?<\/h[23]>/s', '', $part))];
                }
            }

            return ['url' => self::url($locale, $slug), 'title' => $page['title'], 'description' => $page['description'], 'sections' => $sections];
        }, self::slugs());
    }

    /** @return list<array{label: string, pages: list<array>}> */
    public static function nav(string $locale): array
    {
        $groups = [];
        foreach (config('docs.groups') as $key => $slugs) {
            $groups[] = [
                'label' => trans("docs.groups.{$key}", [], $locale),
                'pages' => array_map(fn (string $slug) => self::page($locale, $slug), $slugs),
            ];
        }

        return $groups;
    }
}
