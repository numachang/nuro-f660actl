# nuro-f660actl

NURO 光で使われている ZTE のホームルーター ZXHN F660A を、コマンドラインから操作する非公式ツールです。IP アドレスの固定、DHCP の範囲、UPnP で開いたポート、ログを、管理画面を開かずに扱えます。

*An unofficial command-line tool for the ZTE ZXHN F660A home router, tested only on the version that the Japanese provider NURO Hikari supplies. The commands and their output are in English.*

> [!WARNING]
> - ZTE、NURO 光、そのほかの通信事業者とは関係のない、個人が作ったツールです。動作は保証しません。
> - **自分が管理しているルーターにだけ使ってください。**
> - F660A には公式の API がないので、管理画面と同じ通信をまねています。ルーターの更新で動かなくなることがあります。
> - 設定を間違えると、家のネットワークにつながらなくなることがあります。

## 対応する機種

| 項目 | 動作を確認したもの |
| --- | --- |
| 回線 | NURO 光 |
| 機種 | ZTE ZXHN F660A（1 台） |
| ハードウェア | V1.0 |
| ソフトウェア | V1.0.10P14N6 |
| 実行した PC | Windows 11 |

**同じ F660A でも、プロバイダやソフトウェアの版によって、使えるメニューや画面の作りが違うことがあります。** ほかのプロバイダの F660A では試していません。使うときは、まず `leases` や `bindings` などの見るだけのコマンドで、管理画面と同じ内容が出るかを確かめてください。画面の作りが違うと分かったときは、`the firmware may differ` というエラーで止まります。

## 入れ方

Go 1.27.5 以降が必要です。[mise](https://mise.jdx.dev/) を使うと、このリポジトリに合う版が入ります。

```powershell
git clone https://github.com/numachang/nuro-f660actl
cd nuro-f660actl
mise trust
mise install
mise exec -- go build ./cmd/f660actl
```

リポジトリの名前は `nuro-f660actl`、コマンドの名前は `f660actl` です。できた `f660actl.exe` を、PowerShell では `.\f660actl.exe` として実行します。以下の例では `f660actl` と書きます。

## 使い方

最初に一度、管理画面と同じユーザー名とパスワードでログインします。

```powershell
f660actl login
```

設定を変えるコマンドは、**`--apply` を付けるまで確認だけ**で、ルーターには何も書き込みません。

```powershell
f660actl bind 192.168.1.20 02:00:00:00:00:01           # できるかどうかを確かめる
f660actl bind 192.168.1.20 02:00:00:00:00:01 --apply   # 実際に固定する
```

### 見る

| コマンド | 内容 |
| --- | --- |
| `leases` | ルーターから IP アドレスを受け取った機器 |
| `bindings` | 固定した IP アドレスと、その機器が今使っている IP アドレス |
| `pool` | 自動で配る IP アドレスの範囲 |
| `ports` | 機器が UPnP でインターネット側に開いたポート |
| `upnp` | UPnP が有効かどうか |
| `log` | ルーターのログ |

`leases`、`bindings`、`ports`、`log` は、`--json` を付けると JSON で出力します。

### 変える

| コマンド | 内容 |
| --- | --- |
| `bind <ip> <mac>` | 機器の IP アドレスを固定する |
| `unbind <ip>` | 固定をやめる |
| `rebind <ip> <new-ip>` | 固定した IP アドレスを別のものに変える |
| `pool <first> <last>` | 自動で配る範囲を変える |
| `reserve <first> <last>` | あとで `bind` に使う IP アドレスを、ほかの機器に配られないように取っておく |
| `unreserve <first> <last>` | 取っておいた IP アドレスを戻す |
| `upnp on`、`upnp off` | UPnP を切り替える |
| `log on [level]`、`log off` | ログの保存を切り替える |

固定した IP アドレスは、機器がつなぎ直したときに反映されます。

ルーターのアドレスが `192.168.1.1` でないときは、`--url http://192.168.0.1` のように指定します。すべてのコマンドは `f660actl --help` で見られます。

## 変更するときの動き

1. 今の設定を JSON で保存します。場所は、Windows では `%APPDATA%\f660actl\backup`、Linux では `~/.config/f660actl/backup`、macOS では `~/Library/Application Support/f660actl/backup` です。自動で元に戻す機能はありません。
2. 変更を送ります。
3. ルーターから設定を読み直し、頼んだとおりになったかを確かめます。違っていればエラーにします。

## パスワードの扱い

- ユーザー名とパスワードは、OS の保管場所に入れます。Windows は資格情報マネージャー、macOS はキーチェーン、Linux は Secret Service（GNOME Keyring など）です。Linux で Secret Service が動いていないと、`login` は使えません。
- 消すときは `f660actl logout` を実行します。
- ルーターとの通信は、管理画面と同じ暗号化なしの HTTP です。パスワードはハッシュにして送りますが、信頼できるネットワークの中で使ってください。

## このルーターの癖

確認した 1 台で分かったことです。説明書に見当たらないものもあり、ほかの版では違うかもしれません。

- **固定できる IP アドレスは 10 件まで。** 11 件目は断られます。
- **自動で配る範囲の外の IP アドレスは、固定しても効かないようです。** 登録はできますが、機器には範囲の中の別の IP アドレスが配られました。
- **範囲の一部を除外する設定がありません。** そのため `reserve` は、実在しない機器の MAC アドレス（`02:f6:60:` で始まるもの）で固定の枠を埋めます。この分も 10 件に数えられます。
- **UPnP の登録は 64 件まで。** 古い登録がたまって満杯になると、新しい登録が断られます。`upnp off --apply` に続けて `upnp on --apply` を実行すると全部消え、使っているアプリは順に登録し直します。その間、通信が途切れることがあります。
- **ログの保存は、確認した機器では無効でした。** `log on info --apply` で始まります。時刻の末尾に `Z` が付きますが、UTC ではなく日本時間でした。
- **ログインに 3 回失敗すると、約 1 分ログインできなくなります。**
- **同時に実行すると、ログインを断られることがあります。** コマンドは 1 つずつ実行してください。

## 人に見せるときの注意

`leases`、`bindings`、`ports`、`log`、`page` の出力とバックアップには、家の機器の名前、IP アドレス、MAC アドレスなどが入ります。Issue などに貼る前に消してください。

自分用のメモは、どこかに `.local` という名前のフォルダーを作って入れると、Git の対象から外れます（例: `docs/.local/devices.md`）。

## 開発

```powershell
mise exec -- go vet ./...
mise exec -- go test ./...
```

テストは偽のルーターを使うので、本物には接続しません。ルーターとの通信は `router` パッケージに、コマンドは `cmd/f660actl` にあります。

## ライセンス

[MIT](LICENSE)
