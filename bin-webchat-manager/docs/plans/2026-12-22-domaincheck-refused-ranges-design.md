# 도메인 확인 주소 가드: 거부 대역을 IANA 특수 목적 주소 레지스트리에 맞춤

## 1. 배경과 목표

`pkg/domaincheckhandler/guard.go` 는 고객 도메인 확인 요청이 연결하는 모든 주소를 `net.Dialer.Control` 단계에서 판정한다. 허용 조건은 포트 443, zone 없음, `netip` 의 global unicast 이면서 private 이 아님, `refusedPrefixes` 에 속하지 않음이다.

목표는 `refusedPrefixes` 를 IANA IPv4 Special-Purpose Address Registry 와 IPv6 Special-Purpose Address Registry 에 맞추는 것이다.

출처: 두 레지스트리 모두 2026-12-22 에 조회했으며 레지스트리 갱신일은 2025-10-09 이다.
- https://www.iana.org/assignments/iana-ipv4-special-registry/iana-ipv4-special-registry.xhtml
- https://www.iana.org/assignments/iana-ipv6-special-registry/iana-ipv6-special-registry.xhtml

## 2. 결정

- 고객 웹 서버가 있을 수 없는 블록은 레지스트리의 Globally Reachable 값과 무관하게 거부한다(AS112, AMT, anycast, ORCHIDv2, DET 포함).
- `2001::/23`(IETF Protocol Assignments)은 하위 대역별이 아니라 한 줄로 통째 거부한다. 레지스트리 주석상 더 구체적인 할당이 없으면 전달되지 않는 블록이며, 이후 하위 할당이 추가되어도 거부가 유지된다. 기존 하위 4줄(`2001::/32`, `2001:2::/48`, `2001:10::/28`, `2001:20::/28`)은 이 한 줄로 교체하고 제거한다.
- 변환 대역 `2002::/16`(6to4)과 `64:ff9b::/96`(NAT64)은 정상 고객 웹 서버가 있을 수 없는 변환 대역이므로 계속 거부한다.
- 레지스트리에 없는 방어 항목 `::/96`(IPv4-compatible)과 `fec0::/10`(site-local)은 유지한다.
- `netip` 분류기가 이미 거르는 범위(loopback, link-local, multicast, unspecified, private, `255.255.255.255`)는 prefix 로 중복하지 않는다.
- `isAllowedIP` 의 구조, IPv4-mapped IPv6 의 `Unmap` 판정, zone 주소 거부는 바뀌지 않는다. 설정값, 전역 플래그, 환경변수를 추가하지 않는다.

## 3. 레지스트리 대응

| 레지스트리 항목 | 처리 |
|---|---|
| 0.0.0.0/8, 0.0.0.0/32 | `0.0.0.0/8` (기존) |
| 10/8, 172.16/12, 192.168/16, fc00::/7 | `IsPrivate` |
| 100.64.0.0/10 | 기존 |
| 127/8, ::1, 169.254/16, fe80::/10, ::, 255.255.255.255 | `IsGlobalUnicast` 가 false |
| 192.0.0.0/24 와 그 하위(/29, .8, .9, .10, .170, .171) | `192.0.0.0/24` (기존) |
| 192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24 | 기존 |
| 192.31.196.0/24 AS112-v4 | 추가 |
| 192.52.193.0/24 AMT | 추가 |
| 192.88.99.0/24, 192.88.99.2/32 | `192.88.99.0/24` (기존) |
| 192.175.48.0/24 Direct Delegation AS112 | 추가 |
| 198.18.0.0/15 | 기존 |
| 240.0.0.0/4 | 기존 |
| ::ffff:0:0/96 | `Unmap` 후 IPv4 로 판정 |
| 64:ff9b::/96, 64:ff9b:1::/48 | 기존 |
| 100::/64 | 기존 |
| 100:0:0:1::/64 Dummy IPv6 Prefix | 추가 |
| 2001::/23 와 하위(2001::/32, 2001:1::1, ::2, ::3 의 /128 anycast, 2001:2::/48, 2001:3::/32, 2001:4:112::/48, 2001:10::/28, 2001:20::/28, 2001:30::/28) | `2001::/23` 한 줄 (교체) |
| 2001:db8::/32 | 기존 |
| 2002::/16 | 기존 |
| 2620:4f:8000::/48 Direct Delegation AS112 | 추가 |
| 3fff::/20, 5f00::/16 | 기존 |

## 4. 코드 변경

`refusedPrefixes` 의 최종 내용은 다음과 같다. 주석에는 이 문서의 출처와 조회일, 레지스트리 항목과 방어 항목의 구분을 적는다.

```go
var refusedPrefixes = []netip.Prefix{
	// IPv4
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),

	// IPv6
	netip.MustParsePrefix("::/96"), // not a registry entry: deprecated IPv4-compatible addresses
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("100:0:0:1::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fec0::/10"), // not a registry entry: deprecated site-local addresses
}
```

변경 파일은 `guard.go`(위 목록과 주석), `guard_test.go`(아래 케이스), 이 문서 세 개이다. 서비스 `docs/` 표와 RST 문서가 대상으로 삼는 라우팅, 이벤트, 설정, 모델, 의존성은 바뀌지 않는다.

## 5. 테스트 설계

`Test_isAllowedIP` 의 표에 새 줄마다 첫 주소, 끝 주소, 바로 앞 밖 주소, 바로 뒤 밖 주소를 추가한다. 기존 케이스는 그대로 둔다.

| 대역 | 허용(true) | 거부(false) |
|---|---|---|
| 192.31.196.0/24 | 192.31.195.255, 192.31.197.0 | 192.31.196.0, 192.31.196.255 |
| 192.52.193.0/24 | 192.52.192.255, 192.52.194.0 | 192.52.193.0, 192.52.193.255 |
| 192.175.48.0/24 | 192.175.47.255, 192.175.49.0 | 192.175.48.0, 192.175.48.255 |
| 100:0:0:1::/64 | 100:0:0:2:: | 100:0:0:1::, 100:0:0:1:ffff:ffff:ffff:ffff |
| 2620:4f:8000::/48 | 2620:4f:7fff:ffff:ffff:ffff:ffff:ffff, 2620:4f:8001:: | 2620:4f:8000::, 2620:4f:8000:ffff:ffff:ffff:ffff:ffff |
| 2001::/23 | 2000:ffff:ffff:ffff:ffff:ffff:ffff:ffff, 2001:200:: | 2001::, 2001:1::1, 2001:1::2, 2001:1::3, 2001:3::1, 2001:4:112::1, 2001:30::1, 2001:40::1, 2001:1ff::, 2001:1ff:ffff:ffff:ffff:ffff:ffff:ffff |
| 2001:db8::/32 | 2001:db7:ffff:ffff:ffff:ffff:ffff:ffff, 2001:db9:: | 2001:db8::, 2001:db8:ffff:ffff:ffff:ffff:ffff:ffff |

IPv4-mapped 형태로 새 IPv4 줄을 감싼 주소 `::ffff:192.31.196.1`, `::ffff:192.52.193.1`, `::ffff:192.175.48.1` 은 거부, `::ffff:192.31.195.255` 는 허용 케이스로 추가한다. zone 주소 거부는 기존 `Test_isAllowedIP_zone` 이 그대로 고정한다.

## 6. 검증 절차

1. 케이스를 먼저 추가하고 수정 전 코드에서 실행한다. 수정 전에 실패해야 하는 케이스는 거부 기대 중 기존 목록이 거르지 못하는 주소이다: 새 IPv4 세 블록의 안쪽 주소와 그 IPv4-mapped 형태, `100:0:0:1::` 계열, `2620:4f:8000::` 계열, `2001::/23` 안에서 기존 4줄 밖인 주소(`2001:1::1`~`2001:1::3`, `2001:3::1`, `2001:4:112::1`, `2001:30::1`, `2001:40::1`, `2001:1ff::`, `2001:1ff:ffff:ffff:ffff:ffff:ffff:ffff`). `2001::`, `2001:db8::` 계열처럼 기존 줄이 이미 거르는 거부 케이스와 허용 기대 케이스는 수정 전에도 통과한다.
2. `guard.go` 를 수정하고 전체 테스트가 통과하는지 확인한다.
3. 별도 복사본에서 줄별 변이로 각 케이스가 실패하는지 확인한다.

| 줄 | 넓히기 | 좁히기 | 삭제 |
|---|---|---|---|
| 192.31.196.0/24 | /23 (192.31.197.0) | /25 (192.31.196.255) | 안쪽 케이스 |
| 192.52.193.0/24 | /23 (192.52.192.255) | /25 (192.52.193.255) | 안쪽 케이스 |
| 192.175.48.0/24 | /23 (192.175.49.0) | /25 (192.175.48.255) | 안쪽 케이스 |
| 100:0:0:1::/64 | /62 (100:0:0:2::) | /65 (100:0:0:1:ffff:...) | 안쪽 케이스 |
| 2620:4f:8000::/48 | /47 (2620:4f:8001::) | /49 (2620:4f:8000:ffff:...) | 안쪽 케이스 |
| 2001::/23 | /22 (2001:200::) | /24 (2001:1ff::, 2001:1ff:ffff:...) | 2001:1::1 등 |

`100:0:0:1::/64` 를 `/63` 으로 넓히는 변이는 기존 `100::/64` 가 이미 거부하는 범위만 더하므로 등가 변이이며 변이 대상이 아니다. 옛 4줄은 코드에서 제거한다(남기면 등가 변이가 된다). 수정 뒤 `grep -nE '2001::/32|2001:2::/48|2001:10::/28|2001:20::/28' guard.go` 가 0건임을 확인한다.

4. 저장소의 verification workflow(`go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run`)와 `scripts/check-*.sh` 를 실행한다.
