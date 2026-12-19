@extends('admin.layout')

@section('title', '설치 실패 보고서')

@php
    $labels = ['cause' => '원인', 'step' => '실패 단계', 'version' => '버전', 'os' => '배포판'];
    $filterLabels = $labels + ['role' => '역할', 'install' => '설치 종류'];
@endphp

@section('content')
    <h1>설치 실패 보고서 {{ number_format($total) }}건</h1>

    @if ($filters)
        <div class="filters">
            @foreach ($filters as $field => $value)
                <span class="chip">{{ $filterLabels[$field] }}: {{ $value }}</span>
            @endforeach
            <a href="{{ route('admin.index') }}">필터 지우기</a>
        </div>
    @endif

    @if ($total > 0)
        <div class="grid">
            @foreach ($counts as $field => $values)
                <section class="panel">
                    <h2>{{ $labels[$field] }}</h2>
                    <ul class="counts">
                        @foreach (array_slice($values, 0, 8, true) as $value => $count)
                            <li>
                                <a class="mono" href="{{ route('admin.index', array_merge($filters, [$field => $value])) }}">{{ $value }}</a>
                                <span>{{ $count }}</span>
                            </li>
                        @endforeach
                    </ul>
                </section>
            @endforeach
        </div>
    @endif

    <table>
        <thead>
        <tr>
            <th>받은 시각</th>
            <th>버전</th>
            <th>역할</th>
            <th>실패 단계</th>
            <th>원인</th>
            <th>배포판</th>
            <th>아키텍처</th>
        </tr>
        </thead>
        <tbody>
        @forelse ($reports as $report)
            @php($meta = $report['meta'])
            <tr>
                <td><a href="{{ route('admin.show', $report['id']) }}">{{ $report['received']->format('Y-m-d H:i') }}</a></td>
                <td class="mono">{{ $meta['version'] ?? '' }}</td>
                <td>{{ $meta['role'] ?? '' }}{{ ($meta['install'] ?? '') === 'upgrade' ? ' · 업그레이드' : '' }}</td>
                <td class="mono">{{ $meta['step'] ?? '' }}</td>
                <td class="mono {{ ($meta['cause'] ?? 'none') !== 'none' ? 'cause' : '' }}">{{ $meta['cause'] ?? '' }}</td>
                <td>{{ $meta['os'] ?? '' }}</td>
                <td class="mono">{{ $meta['arch'] ?? '' }}</td>
            </tr>
        @empty
            <tr><td colspan="7" class="empty">보고서가 없습니다.</td></tr>
        @endforelse
        </tbody>
    </table>

    @if ($pages > 1)
        <div class="pager">
            @if ($page > 1)
                <a href="{{ route('admin.index', array_merge($filters, ['page' => $page - 1])) }}">이전</a>
            @endif
            <span>{{ $page }} / {{ $pages }}</span>
            @if ($page < $pages)
                <a href="{{ route('admin.index', array_merge($filters, ['page' => $page + 1])) }}">다음</a>
            @endif
        </div>
    @endif
@endsection
