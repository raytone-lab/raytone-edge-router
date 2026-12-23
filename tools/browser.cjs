'use strict';
const {existsSync}=require('node:fs');
const {chromium}=require(process.env.PLAYWRIGHT_CORE||'playwright-core');

const executablePath=[
 process.env.CHROME_PATH,
 process.env.CHROME_BIN,
 '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
 '/Applications/Chromium.app/Contents/MacOS/Chromium',
 '/usr/bin/google-chrome',
 '/usr/bin/chromium',
 '/usr/bin/chromium-browser'
].find(file=>file&&existsSync(file));

module.exports=()=>chromium.launch({executablePath,headless:true,args:['--disable-background-networking']});
