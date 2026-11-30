package conversation

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-hook-manager/api/models/common"
	"monorepo/bin-hook-manager/pkg/hookpath"
	"monorepo/bin-hook-manager/pkg/servicehandler"
)

// conversationPOST handles POST /conversation/... request.
// @Summary deleiver the message to the conversation-manager
// @Description deleiver the message to the message-manager
// @Produce  json
// @Success 200
// @Router /v1.0/conversation [post]
func conversationPOST(c *gin.Context) {
	ctx := context.Background()
	log := logrus.WithFields(
		logrus.Fields{
			"func":            "customersIDPOST",
			"request_address": c.ClientIP(),
		},
	)

	serviceHandler := c.MustGet(common.OBJServiceHandler).(servicehandler.ServiceHandler)
	challenge, err := serviceHandler.Conversation(ctx, c.Request)
	if err != nil {
		log.Errorf("Could not handle the message correctly. err: %v", err)

		// the counseling-talk provider stops retrying on an authentication failure.
		var ve *cerrors.VoipbinError
		if errors.As(err, &ve) && ve.Status == cerrors.StatusUnauthenticated {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	if challenge != "" {
		c.String(http.StatusOK, challenge)
		return
	}

	// the counseling-talk provider needs a JSON answer with its result code.
	if hookpath.IsKakaoTalk(c.Request.URL.Path) {
		c.JSON(http.StatusOK, gin.H{"code": "A000", "result": "Success"})
		return
	}

	c.AbortWithStatus(http.StatusOK)
}
