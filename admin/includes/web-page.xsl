<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="1.0">
    <xsl:output method="html" doctype-system="about:legacy-compat" encoding="utf-8" />
    <!-- Import include files -->

    <xsl:template match="/node()">
        <html lang="en">
            <head>
                <meta charset="utf-8" />
                <title><xsl:value-of select="$title"/> — Icecast Server</title>

                <link rel="stylesheet" type="text/css" href="/assets/css/style.css" media="screen, print" />
                <link rel="icon" type="image/svg+xml" href="/assets/img/favicon.svg" />
                <script src="/assets/js/public.js"></script>

                <meta name="theme-color" content="#083D4A" />
                <meta name="viewport" content="width=device-width, initial-scale=1.0, user-scalable=yes" />
                <meta name="description" content="Icecast is free server software for streaming multimedia." />
            </head>
            <body>
                <xsl:text disable-output-escaping="yes">
                    &lt;!-- WARNING:
                    DO NOT ATTEMPT TO PARSE ICECAST HTML OUTPUT!
                    The web interface may change completely between releases.
                    If you have a need for automatic processing of server data,
                    please read the appropriate documentation. Latest docs:
                    https://icecast.org/docs/icecast-latest/server-stats.html
                    -->
                </xsl:text>
                <!-- Header and menu -->
                <header>
                    <nav id="main-nav" aria-label="Main">
                        <a href="/" id="branding">
                            <img src="/assets/img/mark.svg" alt="" />
                            <h1>Icecast</h1>
                        </a>
                        <ul>
                            <li><a href="/status.xsl" data-t="Streams">Streams</a></li>
                            <li><a href="/server_version.xsl" data-t="Server">Server</a></li>
                            <li class="right"><button type="button" id="lang" hidden="hidden">Nederlands</button></li>
                            <li class="right"><button type="button" id="theme" hidden="hidden">Dark</button></li>
                        </ul>
                    </nav>
                </header>

                <!-- Content -->
                <main role="main">
                    <xsl:call-template name="content" namespace="http://www.w3.org/1999/xhtml" />
                </main>

                <!-- Footer -->
                <footer>
                    <p><a href="https://icecast.org">Icecast</a></p>
                    <a class="powered" href="https://rhis.nl">Powered by
                        <img class="on-light" src="/assets/img/rhis-logo.svg" alt="RHIS" />
                        <img class="on-dark" src="/assets/img/rhis-logo-wit.svg" alt="RHIS" />
                    </a>
                </footer>
            </body>
        </html>
    </xsl:template>
</xsl:stylesheet>
