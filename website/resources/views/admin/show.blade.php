@extends('admin.layout')

@section('title', $id)

@php
    $labels = [
        'version' => '버전', 'role' => '역할', 'install' => '설치 종류', 'step' => '실패 단계',
        'os' => '배포판', 'arch' => '아키텍처', 'docker' => 'Docker',
    ];
    $lines = $log === null ? [] : explode("\n", rtrim($log, "\n"));
    $sections = array_filter($lines, fn (string $line) => str_starts_with($line, '## '));
    $checks = isset($meta['checks']) ? explode(' ', $meta['checks']) : [];
@endphp

@section('content')
    <a class="back" href="{{ route('admin.index') }}">← 목록으로</a>
    <div class="head">
        <div>
            <h1>{{ $received->format('Y-m-d H:i:s') }} 보고서</h1>
            @isset($meta['cause'])
                @include('admin.causes', ['causes' => $meta['cause']])
            @endisset
        </div>
        <a class="btn" href="{{ route('admin.raw', $id) }}">원문 내려받기</a>
    </div>

    @if ($error !== null)
        <div class="error mono"><b>오류</b>{{ $error }}</div>
    @endif

    <div class="report">
        <aside class="panel facts">
            <h2>서버 정보</h2>
            <dl>
                @foreach ($labels as $field => $label)
                    @isset($meta[$field])
                        <dt>{{ $label }}</dt>
                        <dd class="mono">{{ $meta[$field] }}</dd>
                    @endisset
                @endforeach
                <dt>ID</dt>
                <dd class="mono">{{ $id }}</dd>
            </dl>
            @if ($checks)
                <div class="checks">
                    <h2>서버 점검</h2>
                    <div class="badges">
                        @foreach ($checks as $check)
                            @php($result = \Illuminate\Support\Str::after($check, '='))
                            <span @class(['badge', 'ok' => $result === 'ok', 'warn' => $result === 'warn', 'plain' => ! in_array($result, ['ok', 'warn', 'fail'], true)])>{{ $check }}</span>
                        @endforeach
                    </div>
                </div>
            @endif
        </aside>

        <section class="panel log" aria-label="로그">
            @if ($log !== null)
                <nav>
                    <h2>로그 {{ number_format(count($lines)) }}줄</h2>
                    @foreach ($sections as $number => $section)
                        <a href="#line-{{ $number + 1 }}">{{ substr($section, 3) }}</a>
                    @endforeach
                </nav>
                <pre>@foreach ($lines as $number => $line)<span id="line-{{ $number + 1 }}" @class(['section' => str_starts_with($line, '## ')])>{{ $line }}</span>@endforeach</pre>
            @else
                <p class="empty">이 보고서에는 로그가 없습니다. 로그를 보내기 전 버전의 설치 스크립트가 보냈습니다.</p>
            @endif
        </section>
    </div>
@endsection
