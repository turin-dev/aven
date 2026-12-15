@extends('admin.layout')

@section('title', $id)

@php
    $labels = [
        'version' => '버전', 'role' => '역할', 'install' => '설치 종류', 'step' => '실패 단계', 'cause' => '원인',
        'checks' => '서버 점검', 'os' => '배포판', 'arch' => '아키텍처', 'docker' => 'Docker',
    ];
@endphp

@section('content')
    <h1>{{ $received->format('Y-m-d H:i:s') }} 보고서</h1>

    <div class="panel">
        <dl>
            <dt>ID</dt>
            <dd class="mono">{{ $id }}</dd>
            @foreach ($labels as $field => $label)
                @isset($meta[$field])
                    <dt>{{ $label }}</dt>
                    <dd class="mono">{{ $meta[$field] }}</dd>
                @endisset
            @endforeach
        </dl>
    </div>

    @if ($error !== null)
        <div class="error mono">{{ $error }}</div>
    @endif

    <div class="actions">
        <a href="{{ route('admin.index') }}">목록으로</a>
        <a href="{{ route('admin.raw', $id) }}">원문 내려받기</a>
    </div>

    @if ($log !== null)
        <pre>@foreach (explode("\n", rtrim($log, "\n")) as $line)<span @class(['section' => str_starts_with($line, '## ')])>{{ $line }}</span>@endforeach</pre>
    @else
        <p class="empty panel">이 보고서에는 로그가 없습니다. 로그를 보내기 전 버전의 설치 스크립트가 보냈습니다.</p>
    @endif
@endsection
