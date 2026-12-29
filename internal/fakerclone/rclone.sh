#!/bin/sh
wait_for_release() {
	: >"$1.started"
	polls=0
	while [ ! -e "$1" ]; do
		if [ ! -e "$0" ] || [ "$polls" -ge 600 ]; then
			echo "2026/01/01 00:00:00 ERROR : never released" >&2
			exit 6
		fi
		polls=$((polls + 1))
		sleep 0.05
	done
}
printf '%s\n' "$*" >> "$FAKE_RCLONE_LOG"
env | grep '^RCLONE_' >> "$FAKE_RCLONE_LOG"
cmd=""
target=""
count=-1
stat=0
config=""
noninteractive=0
state=""
rtype=""
while [ $# -gt 0 ]; do
	case "$1" in
	--config)
		shift
		config=$1
		;;
	--max-depth | --size) shift ;;
	--state)
		shift
		state=$1
		;;
	--non-interactive) noninteractive=1 ;;
	--continue | --auth-no-open-browser) ;;
	--count)
		shift
		count=$1
		;;
	--stat) stat=1 ;;
	--ask-password=false | --no-mimetype | --) ;;
	*)
		if [ -z "$cmd" ]; then
			cmd=$1
		elif [ "$cmd" = config ] && [ -z "$sub" ]; then
			sub=$1
		elif [ "$cmd" = config ] && [ -n "$target" ] && [ -z "$rtype" ]; then
			rtype=$1
		elif [ "$cmd" = config ] && [ -n "$target" ]; then
			:
		else
			target=$1
		fi
		;;
	esac
	shift
done
path="$FAKE_RCLONE_ROOT/$(printf '%s' "$target" | sed 's/:/\//')"
case "$cmd" in
version) echo "rclone v1.75.1-fake" ;;
lsjson)
	if [ "$stat" = 1 ]; then
		if [ -n "$FAKE_RCLONE_STAT_FAIL" ] && [ "$(basename "$path")" = "$FAKE_RCLONE_STAT_FAIL" ]; then
			echo "2026/01/01 00:00:00 ERROR : quota exceeded" >&2
			exit 1
		fi
		if [ -d "$path" ]; then
			printf '{"ID":"dir-id","Path":"","Name":"","Size":-1,"IsDir":true}\n'
		elif [ -f "$path" ]; then
			printf '{"ID":"id-%s","Path":"%s","Name":"%s","Size":%s,"IsDir":false}\n' "$(basename "$path")" "$(basename "$path")" "$(basename "$path")" "$(wc -c <"$path" | tr -d ' ')"
		else
			echo "2026/01/01 00:00:00 NOTICE: Failed to lsjson: directory not found" >&2
			exit 3
		fi
		exit 0
	fi
	if [ ! -d "$path" ]; then
		echo "2026/01/01 00:00:00 ERROR : error listing: directory not found" >&2
		exit 3
	fi
	printf '['
	sep=''
	for entry in "$path"/*; do
		[ -e "$entry" ] || continue
		name=$(basename "$entry")
		if [ -d "$entry" ]; then
			printf '%s{"Path":"%s","Name":"%s","Size":-1,"IsDir":true}' "$sep" "$name" "$name"
		else
			printf '%s{"Path":"%s","Name":"%s","Size":%s,"IsDir":false}' "$sep" "$name" "$name" "$(wc -c <"$entry" | tr -d ' ')"
		fi
		sep=','
	done
	if [ -n "$FAKE_RCLONE_DUP" ]; then
		printf '%s{"ID":"dup-%s","Path":"%s","Name":"%s","Size":1,"IsDir":false}' "$sep" "$FAKE_RCLONE_DUP" "$FAKE_RCLONE_DUP" "$FAKE_RCLONE_DUP"
	fi
	printf ']\n'
	;;
cat)
	if [ -n "$FAKE_RCLONE_HOLD" ]; then
		wait_for_release "$FAKE_RCLONE_HOLD"
	fi
	if [ ! -f "$path" ]; then
		echo "2026/01/01 00:00:00 ERROR : object not found" >&2
		exit 4
	fi
	if [ "$count" -ge 0 ]; then
		head -c "$count" "$path"
	else
		cat "$path"
	fi
	printf 'end cat\n' >>"$FAKE_RCLONE_LOG"
	;;
rcat)
	if [ -n "$FAKE_RCLONE_WRITE_HOLD" ]; then
		wait_for_release "$FAKE_RCLONE_WRITE_HOLD"
	fi
	if [ -n "$FAKE_RCLONE_FAIL" ]; then
		echo "2026/01/01 00:00:00 ERROR : upload refused" >&2
		exit 5
	fi
	mkdir -p "$(dirname "$path")"
	cat >"$path"
	;;
authorize)
	echo "2026/01/01 00:00:00 NOTICE: Please go to the following link: http://127.0.0.1:53682/auth?state=fakestate" >&2
	echo "2026/01/01 00:00:00 NOTICE: Waiting for code..." >&2
	if [ -n "$FAKE_RCLONE_SIGNIN" ]; then
		wait_for_release "$FAKE_RCLONE_SIGNIN"
		: >"$FAKE_RCLONE_SIGNIN.finished"
	fi
	printf 'Paste the following into your remote machine --->\n{"access_token":"%s"}\n<---End paste\n' "$FAKE_RCLONE_TOKEN"
	;;
obscure) printf 'obscured-%s\n' "$(od -An -tx1 | tr -d ' \n')" ;;
config)
	case "$sub" in
	create)
		printf '[%s]\ntype = %s\n' "$target" "$rtype" >>"$config"
		if [ "$noninteractive" = 1 ]; then
			printf '{"State":"*oauth-authorize,,,","Option":{"Name":"config_token","Default":""},"Error":""}\n'
		fi
		;;
	dump)
		name=$(sed -n 's/^\[\(.*\)\]$/\1/p' "$config" | head -n 1)
		printf '{"%s":{"type":"drive","token":"%s"}}\n' "$name" "$(printf '{\\"access_token\\":\\"%s\\"}' "$FAKE_RCLONE_TOKEN")"
		;;
	update)
		if [ "$state" = "*oauth-authorize,,," ]; then
			printf 'token = %s\n' "$RCLONE_RESULT" >>"$config"
		fi
		printf '{"State":"","Option":null,"Error":""}\n'
		;;
	esac
	printf 'end config %s\n' "$sub" >>"$FAKE_RCLONE_LOG"
	;;
*)
	echo "fake rclone: unknown command $cmd" >&2
	exit 1
	;;
esac
