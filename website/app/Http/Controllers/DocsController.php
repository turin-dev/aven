<?php

namespace App\Http\Controllers;

use App\Support\Docs;
use App\Support\DocsMarkdown;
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

        return view('docs.show', [
            'locale' => $locale,
            'slug' => $slug,
            'nav' => Docs::nav($locale),
            'title' => $page['title'],
            'description' => $page['description'],
            'html' => (new DocsMarkdown($locale))->html($page['body']),
            'previous' => $at > 0 ? Docs::page($locale, $slugs[$at - 1]) : null,
            'next' => isset($slugs[$at + 1]) ? Docs::page($locale, $slugs[$at + 1]) : null,
        ]);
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
