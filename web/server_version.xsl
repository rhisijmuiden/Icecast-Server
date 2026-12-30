<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="1.0">
    <xsl:include href="includes/web-page.xsl"/>
    <xsl:variable name="title">Server information</xsl:variable>
    <xsl:template name="content">
        <div class="page">
            <h2 data-t="Server information">Server information</h2>
            <section class="box">
                <table class="table-keys">
                    <tbody>
                        <xsl:for-each select="/icestats">
                            <tr><td data-t="Location">Location</td><td><xsl:value-of select="location" /></td></tr>
                            <tr><td data-t="Contact">Contact</td><td><xsl:value-of select="admin" /></td></tr>
                            <tr><td data-t="Host">Host</td><td><xsl:value-of select="host" /></td></tr>
                            <tr><td data-t="Version">Version</td><td><xsl:value-of select="server_id" /></td></tr>
                        </xsl:for-each>
                    </tbody>
                </table>
            </section>
            <p id="message" hidden="hidden"></p>
        </div>
    </xsl:template>
</xsl:stylesheet>
