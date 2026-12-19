<?php

use Illuminate\Support\Facades\Route;
use App\Http\Controllers\AdminController;
use App\Http\Controllers\InstallController;
use App\Http\Controllers\ReportController;
use App\Http\Controllers\SiteController;
use App\Http\Middleware\AdminBasicAuth;
use Illuminate\Cookie\Middleware\AddQueuedCookiesToResponse;
use Illuminate\Cookie\Middleware\EncryptCookies;
use Illuminate\Foundation\Http\Middleware\PreventRequestForgery;
use Illuminate\Session\Middleware\StartSession;
use Illuminate\View\Middleware\ShareErrorsFromSession;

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

    // admin.aven.turin.my: the saved install reports, behind HTTP Basic sign-in.
    Route::domain(config('site.admin_host'))->middleware(['throttle:120,1', AdminBasicAuth::class])->group(function () {
        Route::get('/', [AdminController::class, 'index'])->name('admin.index');
        Route::get('/reports/{id}', [AdminController::class, 'show'])->whereAlphaNumeric('id')->name('admin.show');
        Route::get('/reports/{id}.txt', [AdminController::class, 'raw'])->whereAlphaNumeric('id')->name('admin.raw');
    });

    Route::get('/', [SiteController::class, 'home'])->name('home');
    Route::get('/ko', fn (SiteController $site) => $site->home('ko'))->name('home.ko');
    Route::get('/sitemap.xml', [SiteController::class, 'sitemap'])->name('sitemap');
    Route::get('/llms.txt', fn (SiteController $site) => $site->llms())->name('llms');
    Route::get('/llms-full.txt', fn (SiteController $site) => $site->llms(true))->name('llms.full');
});
