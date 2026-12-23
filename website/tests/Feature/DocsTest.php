<?php

namespace Tests\Feature;

use App\Support\Docs;
use App\Support\DocsMarkdown;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class DocsTest extends TestCase
{
    /** Every Markdown file in docs/<locale>/, listed in config/docs.php or not. */
    public static function pages(): array
    {
        $pages = [];
        foreach (glob(__DIR__.'/../../docs/{en,ko}/*.md', GLOB_BRACE) as $file) {
            $locale = basename(dirname($file));
            $slug = basename($file, '.md');
            $pages["{$locale}/{$slug}"] = [$locale, $slug];
        }

        return $pages;
    }

    #[DataProvider('pages')]
    public function test_every_page_has_an_exercise_or_a_video(string $locale, string $slug): void
    {
        $page = Docs::page($locale, $slug);
        $this->assertNotSame('', $page['title']);
        $this->assertNotSame('', $page['description']);

        $html = (new DocsMarkdown($locale))->html($page['body']);
        $this->assertTrue(
            str_contains($html, 'data-try-start') || str_contains($html, '<video '),
            "docs/{$locale}/{$slug}.md needs a try or a video block (docs/README.md)",
        );
    }

    #[DataProvider('pages')]
    public function test_every_page_is_listed_and_served(string $locale, string $slug): void
    {
        $this->assertContains($slug, Docs::slugs(), "Add {$slug} to config/docs.php");
        $page = Docs::page($locale, $slug);

        $this->get(Docs::url($locale, $slug))->assertOk()->assertSee($page['title'])
            ->assertSee('hreflang="en" href="'.Docs::url('en', $slug).'"', false)
            ->assertSee('hreflang="ko" href="'.Docs::url('ko', $slug).'"', false);
        $this->get(Docs::url($locale, $slug).'.md')->assertOk()->assertSee($page['title'])
            ->assertHeader('Content-Type', 'text/markdown; charset=utf-8');
    }

    #[DataProvider('pages')]
    public function test_links_to_other_pages_work(string $locale, string $slug): void
    {
        $body = Docs::page($locale, $slug)['body'];
        preg_match_all('/\]\(([a-z0-9-]+)\.md/', $body, $pages);
        $this->assertSame([], array_diff($pages[1], Docs::slugs()));

        // Links into the repository's own documentation. The website image is built without it.
        preg_match_all('#'.preg_quote('https://github.com/turin-dev/aven/blob/main/', '#').'([^)\s\#]+)#', $body, $files);
        foreach ($files[1] as $file) {
            $this->assertFileExists(base_path('../'.$file));
        }
    }

    public function test_every_page_exists_in_both_languages(): void
    {
        foreach (Docs::slugs() as $slug) {
            $this->assertFileExists(Docs::path('en', $slug));
            $this->assertFileExists(Docs::path('ko', $slug));

            // The same exercise in both languages: only the words differ.
            $steps = fn (string $locale) => preg_match_all('/ => (.+)$/m', Docs::page($locale, $slug)['body'], $m) ? $m[1] : [];
            $this->assertSame($steps('en'), $steps('ko'), $slug);
        }
    }

    public function test_index_home_and_sitemap_link_to_the_docs(): void
    {
        $this->get('/docs')->assertOk()->assertSee(Docs::url('en', 'install'), false);
        $this->get('/ko/docs')->assertOk()->assertSee(Docs::url('ko', 'install'), false);
        $this->get('/ko')->assertOk()->assertSee('href="'.Docs::url('ko').'"', false);
        $this->get('/sitemap.xml')->assertOk()->assertSee(Docs::url('ko', 'install'), false);
        $this->get('/llms.txt')->assertOk()->assertSee(Docs::url('en', 'install').'.md', false);
    }

    public function test_search_index_covers_titles_headings_and_text(): void
    {
        $index = $this->get('/ko/docs/search.json')->assertOk()->json();
        $this->assertSame(count(Docs::slugs()), count($index));

        $install = $index[array_search('install', Docs::slugs(), true)];
        $this->assertSame(Docs::url('ko', 'install'), $install['url']);
        $this->assertContains('준비물', array_column($install['sections'], 'heading'));

        // A paragraph between the exercise and the first heading.
        $debugging = $this->get('/docs/search.json')->json()[array_search('debugging', Docs::slugs(), true)];
        $this->assertStringContainsString('imitates a few commands', $debugging['sections'][0]['text']);

        // Every heading in the index is an anchor on the page.
        $html = $this->get($install['url'])->getContent();
        foreach (array_filter(array_column($install['sections'], 'id')) as $id) {
            $this->assertStringContainsString('id="'.$id.'"', $html);
        }
    }

    public function test_page_shows_the_exercise_before_the_rest(): void
    {
        $this->get('/docs/variables')->assertSeeInOrder(['<h1>', 'data-try-start', 'data-toc'], false);
    }

    public function test_unknown_pages_are_not_found(): void
    {
        $this->get('/docs/nope')->assertNotFound();
        $this->get('/docs/nope.md')->assertNotFound();
        $this->get('/ko/docs/..%2F..%2F.env')->assertNotFound();
    }

    public function test_blocks_reject_mistakes(): void
    {
        $this->expectException(\UnexpectedValueException::class);
        DocsMarkdown::tryBlock('/', "# Title\nnot a step");
    }

    public function test_escapes_html_and_rewrites_page_links(): void
    {
        $html = (new DocsMarkdown('ko'))->html("<script>x</script>\n\n[a](install.md#top) ==key==\n\n```try /\n# T\n- go **now** => live\n```");

        $this->assertStringNotContainsString('<script>', $html);
        $this->assertStringContainsString('href="'.Docs::url('ko', 'install').'#top"', $html);
        $this->assertStringContainsString('<mark>key</mark>', $html);
        $this->assertStringContainsString('data-done="live"', $html);
        $this->assertStringContainsString('go <strong>now</strong>', $html);
    }
}
