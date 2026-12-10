![freepass-wifi for Linux](https://github.com/freepass-wifi/brand/raw/main/banner/freepass-wifi-banner-linux.png)

# freepass-wifi (Linux)

스타벅스 와이파이(`KT_starbucks`, `KT_starbucks_Secure`)에 연결하면 와이파이 인증 페이지 없이 바로 인터넷을 쓸 수 있게 합니다. 인증 페이지의 "무료 인터넷 사용하기" 버튼을 대신 눌러 줍니다.

[kecan0406/homebrew-freepass-wifi](https://github.com/kecan0406/homebrew-freepass-wifi)의 macOS 구현을 Linux(systemd / NetworkManager / `iw`) 환경에 맞게 포팅한 버전입니다.

## 설치

```bash
curl -fsSL https://raw.githubusercontent.com/freepass-wifi/freepass-wifi/main/install.sh | sh
```

최신 릴리스를 받아 `/usr/local/bin/freepass-wifi`와 systemd 사용자 서비스를 설치하고 켭니다. 설치할 때만 `sudo` 암호를 묻습니다. 업데이트할 때 꺼 두었던 상태는 그대로 둡니다.

`freepass-wifi on`을 실행하기 전에 [동의 내용](#동의-내용)을 읽어 주세요.

소스에서 설치하려면 (`Go 1.22+` 필요):

```bash
make build
./packaging/install.sh bin/freepass-wifi
freepass-wifi on
```

### 지원 환경

- **NetworkManager (`nmcli`)** 기반 배포판 (Ubuntu, Fedora, Debian, Arch, Pop!_OS 등)
- **`iwgetid` / `iw`** 기반 환경 (`iwd`, `wpa_supplicant`, `systemd-networkd`)
- **systemd 사용자 서비스** (`systemctl --user`): `on`/`off`/`status`에 `sudo`가 필요 없습니다

## 동의 내용

이 도구는 인증 페이지의 "무료 인터넷 사용하기" 버튼을 대신 누를 뿐이므로, 켜 두면 버튼을 직접 누를 때와 같이 KT의 아래 두 항목에 동의하게 됩니다.

- KT 무선인터넷 서비스 이용약관
- KT의 개인정보 수집·이용: 단말 MAC 주소, 기기 종류(PC/모바일), 쿠키. 목적은 WiFi 인증과 서비스 제공이며, KT가 3개월간 보유합니다.

**정보를 수집하는 곳은 KT입니다.** **이 도구는 개인정보를 따로 모으지 않으며, KT 인증 페이지 외의 곳으로 보내지도 않습니다.**

약관 전문은 인증 페이지에 표시되며, KT 개인정보처리방침은 <https://first.wifi.olleh.com/starbucks/privacy_new.html>에서 볼 수 있습니다.

끄려면 `freepass-wifi off`를 실행합니다. 켜져 있는지는 `freepass-wifi status`로 확인할 수 있습니다.

## 동작

`KT_starbucks`와 `KT_starbucks_Secure`에 연결되면 백그라운드 데몬(`freepass-wifi run`)이 브라우저와 같은 순서로 KT 포털 요청을 보내 인터넷을 연결합니다.

- 모든 요청은 `SO_BINDTODEVICE`로 해당 Wi-Fi 인터페이스에 직접 바인딩됩니다(커널이 허용하지 않으면 인터페이스 IP 바인딩으로 폴백).
- 처리에 실패하면 `xdg-open`으로 기본 브라우저에서 인증 페이지를 엽니다.
- 다른 와이파이에서는 아무 요청도 보내지 않습니다.
- 로그는 systemd 저널(`journalctl --user -u freepass-wifi`)에서 확인할 수 있습니다.

## 삭제

```bash
freepass-wifi off
rm -f ~/.config/systemd/user/freepass-wifi.service
systemctl --user daemon-reload
sudo rm -f /usr/local/bin/freepass-wifi
```

## 릴리스

`vX.Y.Z` 태그를 올리면 GitHub Actions가 `freepass-wifi-linux-{amd64,arm64}.tar.gz`와 각각의 `.sha256`을 만들어 정식 릴리스에 올립니다. 압축 파일 맨 위에는 `freepass-wifi`와 `install.sh`가 있습니다. 로컬에서는 `make dist`로 같은 파일을 `dist/`에 만듭니다.
