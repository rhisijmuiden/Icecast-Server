<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="1.0">
    <xsl:include href="includes/web-page.xsl"/>
    <xsl:variable name="title">Streams</xsl:variable>

    <xsl:template name="icons">
        <svg class="go" width="18" height="18" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path d="M5 3l13 7-13 7z"/></svg>
        <svg class="pause" width="18" height="18" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path d="M4 4h12v12H4z"/></svg>
    </xsl:template>

    <xsl:template name="name">
        <xsl:choose>
            <xsl:when test="server_name and server_name != 'Unspecified name' and server_name != 'no name'"><xsl:value-of select="server_name" /></xsl:when>
            <xsl:otherwise><xsl:value-of select="substring-after(@mount, '/')" /></xsl:otherwise>
        </xsl:choose>
    </xsl:template>

    <xsl:template name="track">
        <xsl:if test="*[local-name()='creator'] and *[local-name()='title']"><xsl:value-of select="*[local-name()='creator']" />, </xsl:if>
        <xsl:value-of select="*[local-name()='title']" />
    </xsl:template>

    <!-- Icecast keeps the last ten tracks, the current one last -->
    <xsl:template name="now">
        <xsl:choose>
            <xsl:when test="playlist/*[local-name()='trackList']/*[local-name()='track']"><xsl:for-each select="playlist/*[local-name()='trackList']/*[local-name()='track'][last()]"><xsl:call-template name="track" /></xsl:for-each></xsl:when>
            <xsl:otherwise><xsl:value-of select="display-title" /></xsl:otherwise>
        </xsl:choose>
    </xsl:template>

    <xsl:template name="recent">
        <xsl:param name="open" />
        <xsl:variable name="tracks" select="playlist/*[local-name()='trackList']/*[local-name()='track'][position() != last()][*[local-name()='title'] != '']" />
        <details class="recent" data-recent="">
            <xsl:if test="$open"><xsl:attribute name="open">open</xsl:attribute></xsl:if>
            <xsl:if test="not($tracks)"><xsl:attribute name="hidden">hidden</xsl:attribute></xsl:if>
            <summary data-t="Recently played">Recently played</summary>
            <ol>
                <xsl:for-each select="$tracks">
                    <xsl:sort select="position()" data-type="number" order="descending" />
                    <li><time data-at="{*[local-name()='started']}"></time><span><xsl:call-template name="track" /></span></li>
                </xsl:for-each>
            </ol>
        </details>
    </xsl:template>

    <xsl:template name="word">
        <xsl:choose>
            <xsl:when test="listeners = 1"><small data-word="" data-t="listener">listener</small></xsl:when>
            <xsl:otherwise><small data-word="" data-t="listeners">listeners</small></xsl:otherwise>
        </xsl:choose>
    </xsl:template>

    <xsl:template name="content">
        <div data-streams="">
            <xsl:choose>
                <xsl:when test="source[listeners]">
                    <!-- The stream with the most listeners leads the page -->
                    <xsl:for-each select="source[listeners]">
                        <xsl:sort select="listeners" data-type="number" order="descending" />
                        <xsl:if test="position() = 1">
                            <section class="hero" data-mount="{@mount}">
                                <span class="live" data-t="Live now">Live now</span>
                                <h2><xsl:call-template name="name" /></h2>
                                <p class="title" data-title=""><xsl:call-template name="now" /></p>
                                <a class="listen" data-play="" href="{@mount}">
                                    <xsl:call-template name="icons" />
                                    <span data-t="Listen now">Listen now</span>
                                </a>
                                <span class="meta"><span data-listeners=""><xsl:value-of select="listeners" /></span>&#160;<xsl:choose>
                                    <xsl:when test="listeners = 1"><span data-word="" data-t="listener">listener</span></xsl:when>
                                    <xsl:otherwise><span data-word="" data-t="listeners">listeners</span></xsl:otherwise>
                                </xsl:choose></span>
                                <svg class="layers" viewBox="0 0 1200 150" preserveAspectRatio="none" aria-hidden="true">
                                    <path class="l1" d="M-10 26C90 4 170 44 290 30S470-2 600 18 780 40 900 22 1090 2 1210 22V160H-10Z"/>
                                    <path class="l2" d="M-10 70C110 54 190 92 320 78S520 46 650 66 850 96 960 74 1120 52 1210 68V160H-10Z"/>
                                    <path class="l3" d="M-10 112C120 124 210 86 350 100S580 134 700 114 900 90 1000 108 1130 126 1210 106V160H-10Z"/>
                                </svg>
                            </section>
                        </xsl:if>
                    </xsl:for-each>

                    <section class="streams">
                        <h3 data-t="All streams">All streams</h3>
                        <p class="error" id="message" role="alert" hidden="hidden"></p>
                        <xsl:for-each select="source[listeners]">
                            <xsl:sort select="listeners" data-type="number" order="descending" />
                            <xsl:variable name="label"><xsl:call-template name="name" /></xsl:variable>
                            <div class="stream" data-mount="{@mount}">
                                <button class="play" type="button" data-play="" data-label="{$label}" aria-label="Play {$label}"><xsl:call-template name="icons" /></button>
                                <div>
                                    <b><xsl:value-of select="$label" /></b>
                                    <small><xsl:value-of select="@mount" /></small>
                                </div>
                                <div class="now">
                                    <span data-title=""><xsl:call-template name="now" /></span>
                                    <small>
                                        <xsl:choose>
                                            <xsl:when test="server_description and server_description != 'Unspecified description'"><xsl:value-of select="server_description" /></xsl:when>
                                            <xsl:otherwise><xsl:value-of select="server_type" /></xsl:otherwise>
                                        </xsl:choose>
                                        <xsl:if test="number(bitrate) &gt; 0">, <xsl:value-of select="bitrate" /> kbps</xsl:if>
                                    </small>
                                </div>
                                <div class="links">
                                    <a href="{@mount}" data-t="Direct">Direct</a>
                                    <a href="{@mount}.m3u">M3U</a>
                                    <a href="{@mount}.xspf">XSPF</a>
                                </div>
                                <div class="count"><span data-listeners=""><xsl:value-of select="listeners" /></span><xsl:call-template name="word" /></div>
                                <xsl:call-template name="recent"><xsl:with-param name="open" select="position() = 1" /></xsl:call-template>
                            </div>
                        </xsl:for-each>
                    </section>
                </xsl:when>
                <xsl:otherwise>
                    <section class="empty">
                        <h2 data-t="Nothing is playing right now">Nothing is playing right now</h2>
                        <p data-t="Streams appear here as soon as a source connects.">Streams appear here as soon as a source connects.</p>
                    </section>
                    <p id="message" hidden="hidden"></p>
                </xsl:otherwise>
            </xsl:choose>
        </div>
    </xsl:template>
</xsl:stylesheet>
