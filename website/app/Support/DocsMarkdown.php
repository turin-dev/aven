<?php

namespace App\Support;

use League\CommonMark\Environment\Environment;
use League\CommonMark\Event\DocumentParsedEvent;
use League\CommonMark\Extension\CommonMark\CommonMarkCoreExtension;
use League\CommonMark\Extension\CommonMark\Node\Block\FencedCode;
use League\CommonMark\Extension\CommonMark\Node\Inline\Link;
use League\CommonMark\Extension\GithubFlavoredMarkdownExtension;
use League\CommonMark\Extension\HeadingPermalink\HeadingPermalinkExtension;
use League\CommonMark\Extension\Highlight\HighlightExtension;
use League\CommonMark\MarkdownConverter;
use League\CommonMark\Node\Node;
use League\CommonMark\Renderer\ChildNodeRendererInterface;
use League\CommonMark\Renderer\NodeRendererInterface;

/**
 * Markdown to HTML for the docs: GitHub-flavoured Markdown plus two fenced blocks, "try" (steps next to the
 * example dashboard) and "video". docs/README.md describes both.
 */
class DocsMarkdown implements NodeRendererInterface
{
    private MarkdownConverter $page;

    private MarkdownConverter $inline;

    public function __construct(private string $locale)
    {
        $options = ['html_input' => 'escape', 'allow_unsafe_links' => false];
        $links = function (DocumentParsedEvent $event): void {
            foreach ($event->getDocument()->iterator() as $node) {
                // [Variables](variables.md) works on GitHub and points at the page here.
                if ($node instanceof Link && preg_match('/^([a-z0-9-]+)\.md(#.*)?$/', $node->getUrl(), $m)) {
                    $node->setUrl(Docs::url($this->locale, $m[1]).($m[2] ?? ''));
                }
            }
        };

        $inline = new Environment($options);
        $inline->addExtension(new CommonMarkCoreExtension);
        $inline->addEventListener(DocumentParsedEvent::class, $links);
        $this->inline = new MarkdownConverter($inline);

        $page = new Environment($options + ['heading_permalink' => [
            'symbol' => '#', 'insert' => 'after', 'id_prefix' => '', 'fragment_prefix' => '', 'apply_id_to_heading' => true, 'min_heading_level' => 2, 'max_heading_level' => 3,
        ]]);
        $page->addExtension(new CommonMarkCoreExtension);
        $page->addExtension(new GithubFlavoredMarkdownExtension);
        $page->addExtension(new HeadingPermalinkExtension);
        $page->addExtension(new HighlightExtension); // ==text==
        $page->addRenderer(FencedCode::class, $this, 10);
        $page->addEventListener(DocumentParsedEvent::class, $links);
        $this->page = new MarkdownConverter($page);
    }

    public function html(string $markdown): string
    {
        return $this->page->convert($markdown)->getContent();
    }

    public function render(Node $node, ChildNodeRendererInterface $childRenderer): string
    {
        FencedCode::assertInstanceOf($node);
        [$kind, $argument] = array_pad(explode(' ', trim((string) $node->getInfo()), 2), 2, '');

        return match ($kind) {
            'try' => view('docs.try', self::tryBlock($argument, $node->getLiteral()) + ['locale' => $this->locale, 'inline' => $this->inline(...)])->render(),
            'video' => view('docs.video', self::videoBlock($this->locale, $argument, $node->getLiteral()) + ['inline' => $this->inline(...)])->render(),
            default => view('docs.code', ['code' => rtrim($node->getLiteral(), "\n"), 'shell' => $kind === 'sh'])->render(),
        };
    }

    /** @return array{start: string, title: string, steps: list<array{text: string, done: string}>} */
    public static function tryBlock(string $start, string $body): array
    {
        $title = '';
        $steps = [];
        foreach (array_filter(array_map('trim', explode("\n", $body))) as $line) {
            if (str_starts_with($line, '# ')) {
                $title = substr($line, 2);
            } elseif (preg_match('/^- (.+?)(?: => ((?:open|call|live)\b.*))?$/', $line, $m)) {
                $steps[] = ['text' => $m[1], 'done' => $m[2] ?? ''];
            } else {
                throw new \UnexpectedValueException("Unknown line in a try block: {$line}");
            }
        }
        if ($title === '' || $steps === [] || ! str_starts_with($start, '/')) {
            throw new \UnexpectedValueException('A try block needs a start path, a "# title" and "- step" lines');
        }

        return compact('start', 'title', 'steps');
    }

    /** @return array{title: string, src: string, poster: string, chapters: list<array{seconds: int, time: string, text: string}>} */
    public static function videoBlock(string $locale, string $name, string $body): array
    {
        $title = '';
        $chapters = [];
        foreach (array_filter(array_map('trim', explode("\n", $body))) as $line) {
            if (str_starts_with($line, '# ')) {
                $title = substr($line, 2);
            } elseif (preg_match('/^(\d+):(\d\d) (.+)$/', $line, $m)) {
                $chapters[] = ['seconds' => $m[1] * 60 + (int) $m[2], 'time' => "{$m[1]}:{$m[2]}", 'text' => $m[3]];
            } else {
                throw new \UnexpectedValueException("Unknown line in a video block: {$line}");
            }
        }
        // <name>-ko.mp4 when the recording has a version per language, <name>.mp4 when it does not.
        $file = is_file(public_path("media/docs/{$name}-{$locale}.mp4")) ? "{$name}-{$locale}" : $name;
        if ($title === '' || ! is_file(public_path("media/docs/{$file}.mp4")) || ! is_file(public_path("media/docs/{$file}.jpg"))) {
            throw new \UnexpectedValueException("A video block needs a \"# title\", public/media/docs/{$file}.mp4 and {$file}.jpg");
        }
        $version = '?v='.filemtime(public_path("media/docs/{$file}.mp4"));

        return ['title' => $title, 'src' => asset("media/docs/{$file}.mp4").$version, 'poster' => asset("media/docs/{$file}.jpg").$version, 'chapters' => $chapters];
    }

    /** One line of Markdown without the surrounding paragraph. */
    private function inline(string $text): string
    {
        return preg_replace('#^<p>(.*)</p>$#s', '$1', trim($this->inline->convert($text)->getContent()));
    }
}
