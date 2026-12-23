<?php

namespace App\Http\Controllers;

use App\Support\Docs;
use App\Support\DocsMarkdown;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Response;
use Illuminate\Support\Facades\App;
use Illuminate\View\View;

class DocsController extends Controller
{
    public function index(string $locale = 'en'): View
    {
        App::setLocale($locale);

        return view('docs.index', [
            'locale' => $locale,
            'slug' => null,
            'nav' => Docs::nav($locale),
            'title' => __('docs.title'),
            'description' => __('docs.description'),
        ]);
    }

    public function show(string $slug, string $locale = 'en'): View
    {
        $slugs = Docs::slugs();
        $at = array_search($slug, $slugs, true);
        abort_if($at === false, 404);
        App::setLocale($locale);
        $page = Docs::page($locale, $slug);
        $markdown = new DocsMarkdown($locale);
        [$intro, $media, $rest] = array_map($markdown->html(...), Docs::parts($page['body']));
        preg_match_all('/<h2 id="([^"]+)">(.*?)<a /s', $rest, $headings, PREG_SET_ORDER);

        return view('docs.show', [
            'locale' => $locale,
            'slug' => $slug,
            'nav' => Docs::nav($locale),
            'title' => $page['title'],
            'description' => $page['description'],
            'intro' => $intro,
            'media' => $media,
            'html' => $rest,
            'toc' => array_map(fn (array $h) => [$h[1], html_entity_decode(strip_tags($h[2]), ENT_QUOTES | ENT_HTML5)], $headings),
            'previous' => $at > 0 ? Docs::page($locale, $slugs[$at - 1]) : null,
            'next' => isset($slugs[$at + 1]) ? Docs::page($locale, $slugs[$at + 1]) : null,
        ]);
    }

    public function search(string $locale = 'en'): JsonResponse
    {
        return response()->json(Docs::searchIndex($locale), options: JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES)
            ->header('Cache-Control', 'public, max-age=300');
    }

    /** The page's source, for people and tools that prefer Markdown. */
    public function markdown(string $slug, string $locale = 'en'): Response
    {
        abort_unless(in_array($slug, Docs::slugs(), true), 404);
        $page = Docs::page($locale, $slug);

        return response("# {$page['title']}\n\n{$page['description']}\n\n{$page['body']}")
            ->header('Content-Type', 'text/markdown; charset=utf-8');
    }
}
