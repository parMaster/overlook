// the part of Shiki that overlook's page needs: VS Code's Go grammar and its two default themes
import {codeToTokensBase, createShikiPrimitive} from '@shikijs/primitive';
import {createJavaScriptRegexEngine} from '@shikijs/engine-javascript';
import go from '@shikijs/langs/go';
import dark from '@shikijs/themes/dark-plus';
import light from '@shikijs/themes/light-plus';

const shiki = createShikiPrimitive({langs: [go], themes: [dark, light], engine: createJavaScriptRegexEngine()});

// goTokens returns the tokens of each line as {content, color}
window.goTokens = (code, isLight) => codeToTokensBase(shiki, code, {lang: 'go', theme: isLight ? 'light-plus' : 'dark-plus'});
