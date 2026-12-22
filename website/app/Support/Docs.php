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

    /** @return array{slug: string, title: string, description: string, body: string} */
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

        return ['slug' => $slug, 'title' => $meta['title'] ?? '', 'description' => $meta['description'] ?? '', 'body' => ltrim($m[2])];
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
