# FIGlet fonts

These are the fonts the terminal screen sets its name in. They are the real
`.flf` files from the FIGlet font collection, unmodified, embedded into the
binary so the screen never reads from disk to draw its own name.

They were fetched from the font set that ascii-magic.com's text-to-ascii page
serves (`https://pub-76499eb758d942ca8ea20206de006180.r2.dev/text-to-ascii/fonts/`),
which is the same collection as the original FIGlet distribution. `Graffiti.flf`
came from the same collection as shipped with pyfiglet, which mirrors the
original FIGlet distribution.

| File | Font | Author |
| --- | --- | --- |
| `ANSI_Shadow.flf` | ANSI Shadow | unknown; made with the FIGfont editor at patorjk.com |
| `Standard.flf` | Standard | Glenn Chappell & Ian Chai, 3/93 |
| `Slant.flf` | Slant | Glenn Chappell, 3/93 |
| `Big.flf` | Big | Glenn Chappell, 4/93 |
| `Block.flf` | Block | Glenn Chappell, 4/93 |
| `Doom.flf` | Doom | Frans P. de Vries, 18 Jun 1996 |
| `Ghost.flf` | Ghost | myflix, 2004 |
| `Graffiti.flf` | Graffiti | Leigh Purdie & Tim Maggio, 5 Mar 1994 |
| `Mini.flf` | Mini | Glenn Chappell, 4/93 |
| `Small.flf` | Small | Glenn Chappell, 4/93 |
| `Star_Wars.flf` | Star Wars | Ryan Youck, 25 Dec 1994 |

## Licence

Each font carries its own terms in the comment block at the top of the file,
and those terms travel with the file. The Glenn Chappell fonts say:

> Permission is hereby given to modify this font, as long as the modifier's
> name is placed on a comment line.

None of these files have been modified, so no modifier's name is added. The
fonts derived from his work (`Doom`, `Star Wars`) say the same in their own
headers.

If you redistribute Atrui, these files go with it under their own terms, which
are more permissive than Atrui's licence but are not the same as it.
