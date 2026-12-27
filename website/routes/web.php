<?php

use Illuminate\Support\Facades\Route;
use App\Http\Controllers\AdminController;
use App\Http\Controllers\DocsController;
use App\Http\Controllers\InstallController;
use App\Http\Controllers\ReportController;
use App\Http\Controllers\SiteController;
use App\Http\Controllers\AdminAuthController;
use App\Http\Middleware\AdminAccess;
use App\Http\Middleware\AdminResponseHeaders;
use Illuminate\Cookie\Middleware\AddQueuedCookiesToResponse;
use Illuminate\Cookie\Middleware\EncryptCookies;
use Illuminate\Foundation\Http\Middleware\PreventRequestForgery;
use Illuminate\Session\Middleware\StartSession;
use Illuminate\View\Middleware\ShareErrorsFromSession;

// Only the admin host uses Laravel sessions and CSRF protection.
Route::domain(config('site.admin_host'))->middleware(['throttle:120,1', AdminResponseHeaders::class])->group(function () {
    Route::get('/auth/login', [AdminAuthController::class, 'login'])->name('admin.login');
    Route::get('/auth/callback', [AdminAuthController::class, 'callback'])->name('admin.callback');
    Route::post('/auth/logout', [AdminAuthController::class, 'logout'])->name('admin.logout');

    Route::middleware(AdminAccess::class)->group(function () {
        Route::get('/', [AdminController::class, 'index'])->name('admin.index');
        Route::get('/reports/{id}', [AdminController::class, 'show'])->whereAlphaNumeric('id')->name('admin.show');
        Route::get('/reports/{id}.txt', [AdminController::class, 'raw'])->whereAlphaNumeric('id')->name('admin.raw');
    });
});

// The site is static content: no sessions or cookies, so responses stay cacheable.
Route::withoutMiddleware([
    EncryptCookies::class,
    AddQueuedCookiesToResponse::class,
    StartSession::class,
    ShareErrorsFromSession::class,
    PreventRequestForgery::class,
])->group(function () {
    // install.aven.turin.my: the installer script itself, for `curl … | sh`.
    Route::domain(config('site.install_host'))->group(function () {
        Route::get('/', InstallController::class)->name('install');
        Route::get('/install-server.sh', InstallController::class);
    });

    // report.aven.turin.my: failed-install reports.
    Route::domain(config('site.report_host'))->group(function () {
        Route::get('/', [ReportController::class, 'info'])->name('report.info');
        Route::post('/', [ReportController::class, 'store'])->middleware('throttle:10,60')->name('report.store');
    });

    Route::get('/', [SiteController::class, 'home'])->name('home');
    Route::get('/ko', fn (SiteController $site) => $site->home('ko'))->name('home.ko');
    // docs/<locale>/<slug>.md, as a page and as the Markdown source.
    Route::get('/docs', fn (DocsController $docs) => $docs->index())->name('docs');
    Route::get('/docs/search.json', fn (DocsController $docs) => $docs->search())->name('docs.search');
    Route::get('/docs/{slug}.md', fn (DocsController $docs, string $slug) => $docs->markdown($slug))->name('docs.markdown');
    Route::get('/docs/{slug}', fn (DocsController $docs, string $slug) => $docs->show($slug))->name('docs.show');
    Route::get('/ko/docs', fn (DocsController $docs) => $docs->index('ko'))->name('docs.ko');
    Route::get('/ko/docs/search.json', fn (DocsController $docs) => $docs->search('ko'))->name('docs.ko.search');
    Route::get('/ko/docs/{slug}.md', fn (DocsController $docs, string $slug) => $docs->markdown($slug, 'ko'))->name('docs.ko.markdown');
    Route::get('/ko/docs/{slug}', fn (DocsController $docs, string $slug) => $docs->show($slug, 'ko'))->name('docs.ko.show');

    Route::get('/sitemap.xml', [SiteController::class, 'sitemap'])->name('sitemap');
    Route::get('/llms.txt', fn (SiteController $site) => $site->llms())->name('llms');
    Route::get('/llms-full.txt', fn (SiteController $site) => $site->llms(true))->name('llms.full');
});
