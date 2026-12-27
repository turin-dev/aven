@extends('admin.layout')

@section('title', '설치 실패 보고서')

@php
    $labels = ['cause' => '원인', 'step' => '실패 단계', 'version' => '버전', 'os' => '배포판'];
    $filterLabels = $labels + ['role' => '역할', 'install' => '설치 종류'];
    $names = ['none' => '미분류', 'unknown' => '알 수 없음'];
@endphp

@section('content')
    <div class="head">
        <h1>설치 실패 보고서 {{ number_format($total) }}건</h1>
        @if ($filters)
            <div class="filters">
                @foreach ($filters as $field => $value)
                    <a class="chip" href="{{ route('admin.index', array_diff_key($filters, [$field => true])) }}" title="이 필터 지우기">{{ $filterLabels[$field] }}: {{ $names[$value] ?? $value }} <span aria-hidden="true">×</span></a>
                @endforeach
                <a class="clear" href="{{ route('admin.index') }}">필터 지우기</a>
            </div>
        @endif
    </div>

    @if ($total > 0)
        <section class="panel summary" aria-label="요약">
            <div class="stat">
                <p class="label">최근 24시간</p>
                <p class="value">{{ number_format($recent['day']) }}</p>
                <p class="note">새로 받은 보고서</p>
            </div>
            <div class="stat">
                <p class="label">최근 7일</p>
                <p class="value">{{ number_format($recent['week']) }}</p>
                <p class="note">직전 7일 {{ number_format($recent['previousWeek']) }}건</p>
            </div>
            <div class="stat">
                <p class="label">가장 많은 원인</p>
                @if ($topCause !== null)
                    <p class="value code" title="{{ $topCause }}">{{ $topCause }}</p>
                    <p class="note">{{ number_format($counts['cause'][$topCause]) }}건</p>
                @else
                    <p class="value">–</p>
                    <p class="note">분류된 원인 없음</p>
                @endif
            </div>
            <div class="trend">
                <p class="label"><span>최근 30일</span><span>하루 최대 {{ number_format(max($daily)) }}건</span></p>
                <div class="bars" role="img" aria-label="최근 30일 동안 받은 보고서 {{ array_sum($daily) }}건">
                    @foreach ($daily as $date => $count)
                        <span style="--h: {{ round($count / max(1, max($daily)) * 100, 1) }}%" title="{{ $date }} · {{ $count }}건"></span>
                    @endforeach
                </div>
                <div class="axis"><span>{{ substr(array_key_first($daily), 5) }}</span><span>{{ substr(array_key_last($daily), 5) }}</span></div>
                <details class="daily">
                    <summary>날짜별 건수 보기</summary>
                    <div class="scroll" tabindex="0" role="region" aria-label="날짜별 건수">
                    <table>
                        <thead><tr><th scope="col">날짜</th><th scope="col">건수</th></tr></thead>
                        <tbody>
                        @foreach (array_reverse($daily, true) as $date => $count)
                            <tr><th scope="row">{{ $date }}</th><td>{{ number_format($count) }}</td></tr>
                        @endforeach
                        </tbody>
                    </table>
                    </div>
                </details>
            </div>
        </section>

        <div class="breakdowns">
            @foreach ($counts as $field => $values)
                <section class="panel">
                    <h2>{{ $labels[$field] }}</h2>
                    <ul>
                        @foreach (array_slice($values, 0, 8, true) as $value => $count)
                            <li>
                                <a style="--w: {{ round($count / $total * 100, 1) }}%" href="{{ route('admin.index', array_merge($filters, [$field => $value])) }}">
                                    <span class="mono">{{ $names[$value] ?? $value }}</span>
                                    <b>{{ number_format($count) }}</b>
                                </a>
                            </li>
                        @endforeach
                    </ul>
                </section>
            @endforeach
        </div>
    @endif

    <div class="panel list">
        <table>
            <thead>
            <tr>
                <th>받은 시각</th>
                <th>원인</th>
                <th>실패 단계</th>
                <th>버전</th>
                <th>배포판 · 아키텍처</th>
                <th>역할</th>
            </tr>
            </thead>
            <tbody>
            @forelse ($reports as $report)
                @php($meta = $report['meta'])
                <tr>
                    <td><a class="open" href="{{ route('admin.show', $report['id']) }}">{{ $report['received']->format('Y-m-d H:i') }}</a></td>
                    <td>@isset($meta['cause'])@include('admin.causes', ['causes' => $meta['cause']])@endisset</td>
                    <td class="mono">{{ $meta['step'] ?? '' }}</td>
                    <td class="mono">{{ $meta['version'] ?? '' }}</td>
                    <td>{{ $meta['os'] ?? '' }} <span class="muted mono">{{ $meta['arch'] ?? '' }}</span></td>
                    <td>{{ $meta['role'] ?? '' }}{{ ($meta['install'] ?? '') === 'upgrade' ? ' · 업그레이드' : '' }}</td>
                </tr>
            @empty
                <tr class="none"><td colspan="6"><p class="empty">보고서가 없습니다.</p></td></tr>
            @endforelse
            </tbody>
        </table>
    </div>

    @if ($pages > 1)
        <nav class="pager" aria-label="페이지">
            @if ($page > 1)
                <a class="btn" href="{{ route('admin.index', array_merge($filters, ['page' => $page - 1])) }}">이전</a>
            @endif
            <span>{{ $page }} / {{ $pages }}</span>
            @if ($page < $pages)
                <a class="btn" href="{{ route('admin.index', array_merge($filters, ['page' => $page + 1])) }}">다음</a>
            @endif
        </nav>
    @endif
@endsection
