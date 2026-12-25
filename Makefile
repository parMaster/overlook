.PHONY: install update shiki screenshot

# draw the README's picture again, after a change in how the page looks; needs macOS and Chrome
screenshot:
	OVERLOOK_SCREENSHOT=docs/screenshot.png go test -count=1 -run TestScreenshot .

# build this clone and install it
install:
	go install .

# install the newest release; this clone stays as it is
update:
	go install github.com/parMaster/overlook@latest

# build the Go highlighter of the page again, after a change in tools/shiki
shiki:
	npm ci --prefix tools/shiki --ignore-scripts
	npm run build --prefix tools/shiki
