.PHONY: install update shiki screenshot landing landing-deploy

# build the landing page with its demo into landing/dist; needs only Go and git
landing:
	OVERLOOK_LANDING=landing/dist go test -count=1 -run 'TestLanding$$' .

# build the landing page and copy it to the folder that the web server serves: LANDING_DIR=/path make landing-deploy
landing-deploy:
	@test -n "$(LANDING_DIR)" || { echo "set LANDING_DIR to the folder that the web server serves"; exit 1; }
	$(MAKE) landing
	mkdir -p "$(LANDING_DIR)"
	cp landing/dist/index.html landing/dist/demo.html landing/dist/screenshot.png "$(LANDING_DIR)/"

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
