package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/zerosonesfun/cs3-cli/internal/api"
	"github.com/zerosonesfun/cs3-cli/internal/auth"
	"github.com/zerosonesfun/cs3-cli/internal/config"
	"github.com/zerosonesfun/cs3-cli/internal/offline"
	"github.com/zerosonesfun/cs3-cli/internal/ui"
)

func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "cs3",
		Short:         "Ctrl+Shift+3 command-line client",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMenu(cmd.Context())
		},
	}
	root.AddCommand(
		cmdLogin(),
		cmdLogout(),
		cmdWhoami(),
		cmdFeed(),
		cmdPost(),
		cmdMine(),
		cmdWall(),
		cmdQuote(),
		cmdBits(),
		cmdPings(),
		cmdReminders(),
		cmdReport(),
		cmdChat(),
		cmdBlocks(),
		cmdBlock(),
		cmdUnblock(),
		cmdSearch(),
		cmdClick(),
		cmdSettings(),
		cmdInstallPath(),
	)
	return root
}

func client(needAuth bool) (*api.Client, error) {
	base, err := config.BaseURL()
	if err != nil {
		return nil, err
	}
	tok := ""
	if needAuth {
		tok, err = auth.RequireToken()
		if err != nil {
			return nil, err
		}
	}
	return api.New(base, tok), nil
}

func cmdLogin() *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Log in with username (or email) and password",
		RunE: func(cmd *cobra.Command, args []string) error {
			return doLogin(cmd.Context())
		},
	}
}

func doLogin(ctx context.Context) error {
	login, err := ui.ReadLine("Username or email: ")
	if err != nil {
		return err
	}
	pass, err := ui.ReadPassword("Password: ")
	if err != nil {
		return err
	}
	defer clearString(&pass)
	if login == "" || pass == "" {
		clearString(&pass)
		return fmt.Errorf("login and password are required")
	}
	c, err := client(false)
	if err != nil {
		clearString(&pass)
		return err
	}
	token, user, err := c.Login(ctx, login, pass)
	clearString(&pass)
	if err != nil {
		return err
	}
	if err := auth.SaveToken(token); err != nil {
		return fmt.Errorf("could not store token securely: %w", err)
	}
	cfg, _ := config.Load()
	cfg.Username = user.Username
	_ = config.Save(cfg)
	if authed, err := client(true); err == nil {
		syncOfflineHide(ctx, authed, user.Username)
	}
	ui.Printf("Logged in as %s.\n", user.Username)
	return nil
}

func clearString(s *string) {
	if s == nil {
		return
	}
	b := []byte(*s)
	for i := range b {
		b[i] = 0
	}
	*s = ""
}

func clearLocalSession() {
	cfg, err := config.Load()
	_ = auth.ClearToken()
	if err != nil {
		return
	}
	cfg.Username = ""
	_ = config.Save(cfg)
}

func formatErr(err error) error {
	var ae *api.APIError
	if errors.As(err, &ae) && ae.Unauthorized() {
		clearLocalSession()
		return fmt.Errorf("%w — run: cs3 login", ae)
	}
	if offline.IsNetwork(err) {
		return fmt.Errorf("a connection is required")
	}
	return err
}

func isUnauthorized(err error) bool {
	var ae *api.APIError
	return errors.As(err, &ae) && ae.Unauthorized()
}

func cmdLogout() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke this CLI token and clear local credentials",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if c, err := client(true); err == nil {
				_ = c.Logout(ctx)
			}
			clearLocalSession()
			ui.Println("Logged out.")
			return nil
		},
	}
}

func cmdWhoami() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the logged-in account",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client(true)
			if err != nil {
				return err
			}
			u, err := c.Me(cmd.Context())
			if err != nil {
				return formatErr(err)
			}
			ui.Printf("%s\n", u.Username)
			return nil
		},
	}
}

func cmdFeed() *cobra.Command {
	return &cobra.Command{
		Use:   "feed",
		Short: "Show latest 20 global feed posts; pick a number to read and comment",
		RunE: func(cmd *cobra.Command, args []string) error {
			return browseLatestFeed(cmd.Context())
		},
	}
}

func browseLatestFeed(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	posts, _, err := loadFeedPosts(ctx, c)
	if err != nil {
		return err
	}
	if len(posts) == 0 {
		ui.Println("No posts.")
		return nil
	}
	printPosts(posts)
	for {
		choice, err := ui.ReadLine("Post # / quote @user (b = back): ")
		if err != nil {
			return err
		}
		choice = strings.TrimSpace(choice)
		if choice == "" || isBackCmd(choice) {
			return nil
		}
		if u, ok := parseQuoteChoice(choice); ok {
			if err := showQuote(ctx, u); err != nil {
				if isUnauthorized(err) {
					return err
				}
				ui.Printf("Error: %v\n", err)
				continue
			}
			posts, _, err = loadFeedPosts(ctx, c)
			if err != nil {
				return err
			}
			if len(posts) == 0 {
				ui.Println("No posts.")
				return nil
			}
			printPosts(posts)
			continue
		}
		n, err := strconv.Atoi(choice)
		if err != nil || n < 1 || n > len(posts) {
			ui.Printf("Pick a number between 1 and %d, quote @user, or b to go back.\n", len(posts))
			continue
		}
		back, err := showPostThread(ctx, posts[n-1].ID)
		if err != nil {
			if isUnauthorized(err) {
				return err
			}
			ui.Printf("Error: %v\n", err)
			continue
		}
		if back {
			return nil
		}
	}
}

func isBackCmd(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "b", "m", "0":
		return true
	default:
		return false
	}
}

func printWritingPromptQuote(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	ui.Printf("  | %s\n\n", text)
}

func printWritingPromptQuoteLine(text string, max int) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	ui.Printf("    | %s\n", ui.Truncate(text, max))
}

func isHelpCmd(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "2", "h", "help", "?":
		return true
	default:
		return false
	}
}

func printMenuHelp() {
	ui.Println("Type a menu number. 0 or q quits.")
	ui.Println()
	ui.Println("Feed: type a post number to read and comment.")
	ui.Println("  b goes back (also m, or Enter at the list).")
	ui.Println("  quote @user opens their wall and clears \"N.")
	ui.Println("  Comment: several lines, then a line with only .")
	ui.Println("  b then . skips the comment. A lone . skips posting, then b.")
	ui.Println("  Chess: /chess, /chess w/ @user, /chess join, /m e2/e4 as a comment.")
	ui.Println("  Tic-tac-toe: /tic-tac-toe, /tic-tac-toe join, /t 5 or /t b2 as a comment.")
	ui.Println()
	ui.Println("Pings: type a ping number to open it (moves to Past).")
	ui.Println("  cs3 pings past - opened archive; c clears all past.")
	ui.Println("  Related comment and mention pings for the same post can be dismissed together.")
	ui.Println("  cs3 reminders - upcoming highlight reminders; type a number to delete.")
	ui.Println()
	ui.Println("Thoughts: same . to finish, then confirm. Art and polls are read-only.")
	ui.Println("Up to 3 links per thought or comment.")
	ui.Println()
	ui.Println("Special:")
	ui.Println("  b     back")
	ui.Println("  .     end a thought or comment")
	ui.Println("  h / ? this help")
	ui.Println("  p     answer today's writing prompt (when offered)")
	ui.Println("  0 / q quit from the main menu")
	ui.Println()
	ui.Println("Also: cs3 quote @username")
	ui.Println("      cs3 bits [@user] · cs3 bits --months [--before=YYYY-MM]")
	ui.Println("      cs3 reminders - upcoming reminders (menu 12)")
	ui.Println("      cs3 report replies - moderator replies to your reports")
	ui.Println("      cs3 chat - scheduled chatroom when a session is live")
	ui.Println("      cs3 blocks · cs3 block @user · cs3 unblock @user")
	ui.Println("Log out ends this CLI session. Quit does not.")
}

func cmdPost() *cobra.Command {
	// Manual dispatcher so `cs3 post <id>` works alongside create/edit/delete.
	// Cobra treats unknown first args as missing subcommands when AddCommand is used.
	var noToot bool
	cmd := &cobra.Command{
		Use:   "post [create|edit|delete|<id>]",
		Short: "Show, create, edit, or delete posts",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			switch args[0] {
			case "create":
				if len(args) != 1 {
					return fmt.Errorf("usage: cs3 post create [--no-toot]")
				}
				return composePost(cmd.Context(), !noToot)
			case "edit":
				if len(args) != 2 {
					return fmt.Errorf("usage: cs3 post edit <id>")
				}
				return editPost(cmd.Context(), args[1])
			case "delete":
				if len(args) != 2 {
					return fmt.Errorf("usage: cs3 post delete <id>")
				}
				return deletePost(cmd.Context(), args[1], true)
			default:
				if len(args) != 1 {
					return fmt.Errorf("usage: cs3 post <id>")
				}
				_, err := showPostThread(cmd.Context(), args[0])
				return err
			}
		},
	}
	cmd.Flags().BoolVar(&noToot, "no-toot", false, "keep this post on this site only (skip Fediverse share)")
	return cmd
}

func loadFeedPosts(ctx context.Context, c *api.Client) ([]api.Post, bool, error) {
	posts, err := c.Feed(ctx, 1)
	user := localUsername()
	if err != nil {
		if offline.IsNetwork(err) {
			if page, ok := offline.LoadFeed(user); ok {
				ui.Println(offlineSavedLine(page.SavedAt))
				return page.Posts, true, nil
			}
		}
		return nil, false, formatErr(err)
	}
	offline.StoreFeed(user, posts)
	syncOfflineHide(ctx, c, user)
	return posts, false, nil
}

func syncOfflineHide(ctx context.Context, c *api.Client, user string) {
	if user == "" || c == nil {
		return
	}
	hidden, err := c.HiddenBlocks(ctx)
	if err != nil {
		return
	}
	offline.SaveHide(user, offline.HideState{
		Usernames:      hidden.Usernames,
		Viewer:         hidden.Viewer,
		CommentBlocked: hidden.CommentBlocked,
		CommentContent: hidden.CommentContent,
		PhraseOn:       hidden.BlockContentPhraseOn,
		Phrase:         hidden.BlockContentPhrase,
		PhraseMain:     hidden.BlockContentPhraseMainFeedOnly,
		RegexOn:        hidden.BlockContentRegexOn,
		Regex:          hidden.BlockContentRegex,
		RegexMain:      hidden.BlockContentRegexMainFeedOnly,
	})
}

func localUsername() string {
	cfg, err := config.Load()
	if err != nil {
		return ""
	}
	return cfg.Username
}

func offlineSavedLine(saved time.Time) string {
	if saved.IsZero() {
		return "Offline · saved"
	}
	return "Offline · saved " + saved.Local().Format("2006-01-02 15:04")
}

func printThreadComment(n int, cm api.Comment) {
	body := cm.Body
	if cm.BlockedPlaceholder && !cm.ContentBlocked && strings.TrimSpace(cm.UnhideBody) != "" {
		body = cm.UnhideBody
	}
	ui.Printf("%d. %s · %s\n   %s\n", n, formatUsername(cm.Username, cm.WallQuoteCount), cm.CreatedAt, indentBody(ui.FormatBody(body)))
	if cm.Chess != nil && !cm.BlockedPlaceholder {
		if board := ui.FormatChessBoard(cm.Chess.Board); board != "" {
			ui.Printf("   %s\n", indentBody(board))
		}
	}
	if cm.Ttt != nil && !cm.BlockedPlaceholder {
		if board := ui.FormatTttBoard(cm.Ttt.Board); board != "" {
			ui.Printf("   %s\n", indentBody(board))
		}
	}
}

func appendCommentBatch(comments []api.Comment, batch []api.Comment) []api.Comment {
	if len(batch) == 0 {
		return comments
	}
	seen := make(map[string]bool, len(comments))
	for _, cm := range comments {
		seen[cm.ID] = true
	}
	for _, cm := range batch {
		if seen[cm.ID] {
			continue
		}
		seen[cm.ID] = true
		comments = append(comments, cm)
	}
	return comments
}

func showPostThread(ctx context.Context, id string) (backToMenu bool, err error) {
	return showPostThreadAtLeast(ctx, id, 0)
}

func showPostThreadAtLeast(ctx context.Context, id string, minFill int) (backToMenu bool, err error) {
	c, err := client(true)
	if err != nil {
		return false, err
	}
	readOnly := false
	var partial bool
	var hasMore bool
	var nextOffset int
	user := localUsername()
	// Only use offline depth when a caller already asked to refill (chess/ttt reload).
	if minFill > 0 {
		if cached, ok := offline.LoadThread(user, id); ok && len(cached.Comments) > minFill {
			minFill = len(cached.Comments)
		}
	}
	post, comments, game, ttt, hasMore, nextOffset, err := c.PostThread(ctx, id)
	if err != nil {
		if !offline.IsNetwork(err) {
			return false, formatErr(err)
		}
		page, ok := offline.LoadThread(user, id)
		if !ok {
			return false, fmt.Errorf("this discussion is not on this device")
		}
		post, comments = page.Post, page.Comments
		partial = page.Partial
		hasMore = false
		nextOffset = 0
		readOnly = true
		ui.Println(offlineSavedLine(page.SavedAt))
	} else {
		syncOfflineHide(ctx, c, user)
		offline.StoreThread(user, post, comments)
		// Chess/ttt reload: quietly refill past the first 500 to prior depth.
		for hasMore && len(comments) < minFill {
			if nextOffset <= 0 {
				break
			}
			batch, batchMore, batchNext, fetchErr := c.PostComments(ctx, id, nextOffset, 100)
			if fetchErr != nil {
				break
			}
			if len(batch) == 0 {
				hasMore = false
				break
			}
			comments = appendCommentBatch(comments, batch)
			offline.StoreThread(user, post, comments)
			hasMore = batchMore
			nextOffset = batchNext
			if !batchMore {
				break
			}
			if batchNext <= 0 {
				hasMore = false
				break
			}
		}
	}
	meta := formatUsername(post.Username, post.WallQuoteCount)
	if post.IsBubbled {
		meta = "bubbled • " + meta
	}
	meta += postPermalinkContext(post)
	ui.Printf("\n%s · %s · %s", meta, post.CreatedAt, post.ID)
	if post.IsBubbled {
		ui.Printf("\n%s", bubbleNotice)
	}
	if post.IsArt {
		ui.Printf(" [art]\n")
		printWritingPromptQuote(post.WritingPromptText)
		ui.Printf("%s\n\n", ui.FormatArt(post.Body, post.ArtColors, false))
	} else if post.IsPoll {
		ui.Printf(" [poll]\n")
		printWritingPromptQuote(post.WritingPromptText)
		ui.Printf("%s\n\n", ui.FormatBody(post.Body))
	} else {
		ui.Printf("\n")
		printWritingPromptQuote(post.WritingPromptText)
		ui.Printf("%s\n\n", ui.FormatBody(post.Body))
	}
	if len(comments) == 0 {
		ui.Println("(no comments)")
	} else {
		ui.Printf("--- comments (%d) ---\n", len(comments))
		for i, cm := range comments {
			if i > 0 {
				ui.Println()
				ui.Println("---")
			}
			printThreadComment(i+1, cm)
		}
	}
	ui.Println()
	if !readOnly {
		for hasMore {
			if nextOffset <= 0 {
				break
			}
			more, confErr := ui.Confirm("Load more comments?")
			if confErr != nil {
				return false, confErr
			}
			if !more {
				break
			}
			batch, batchMore, batchNext, fetchErr := c.PostComments(ctx, id, nextOffset, 100)
			if fetchErr != nil {
				ui.Printf("Error: %v\n", formatErr(fetchErr))
				break
			}
			if len(batch) == 0 {
				hasMore = false
				break
			}
			beforeLen := len(comments)
			comments = appendCommentBatch(comments, batch)
			offline.StoreThread(user, post, comments)
			added := comments[beforeLen:]
			for i, cm := range added {
				ui.Println()
				ui.Println("---")
				printThreadComment(beforeLen+i+1, cm)
			}
			if len(added) > 0 {
				ui.Println()
			}
			hasMore = batchMore
			nextOffset = batchNext
			if batchMore && batchNext <= 0 {
				hasMore = false
			}
		}
	}
	if readOnly {
		if partial || post.CommentCount > len(comments) {
			ui.Println("More comments need a connection.")
		}
		ui.Println("Commenting needs a connection.")
		return waitForBack()
	}
	if post.Status != "" && post.Status != "visible" {
		return waitForBack()
	}
	return promptComment(ctx, c, post.ID, game, ttt, user, len(comments))
}

func promptComment(ctx context.Context, c *api.Client, postID string, game *api.ChessGame, ttt *api.TttGame, user string, loadedComments int) (backToMenu bool, err error) {
	for {
		if game != nil {
			ui.Println("Chess: " + strings.Join(api.ChessCommands(game, user), " · "))
		}
		if ttt != nil {
			ui.Println("Tic-tac-toe: " + strings.Join(api.TttCommands(ttt, user), " · "))
		}
		ui.Println("Comment (end with . on its own line; b then . to skip):")
		body, err := ui.ReadMultiline(".")
		if err != nil {
			return false, err
		}
		if isBackCmd(body) {
			return true, nil
		}
		if strings.TrimSpace(body) == "" {
			break
		}
		if err := api.ValidateCommentBody(body); err != nil {
			ui.Printf("%v\n", err)
			continue
		}
		key := api.NewIdempotencyKey()
		chess := api.IsChessCommand(body)
		tttCmd := api.IsTttCommand(body)
		version := 0
		tttVersion := 0
		if chess && game != nil {
			version = game.Version
		}
		if tttCmd && ttt != nil {
			tttVersion = ttt.Version
		}
		if _, _, err := c.CreateCommentChess(ctx, postID, body, key, version, tttVersion); err != nil {
			err = formatErr(err)
			if isUnauthorized(err) {
				return false, err
			}
			ui.Printf("Error: %v\n", err)
			var ae *api.APIError
			if (chess || tttCmd) && errors.As(err, &ae) && ae.Status == 409 {
				return showPostThreadAtLeast(ctx, postID, loadedComments)
			}
			if errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404 || ae.Status >= 500) {
				break
			}
			continue
		}
		ui.Println("Posted.")
		if chess || tttCmd {
			return showPostThreadAtLeast(ctx, postID, loadedComments+1)
		}
		break
	}
	return waitForBack()
}

func waitForBack() (backToMenu bool, err error) {
	for {
		choice, err := ui.ReadLine("b = back: ")
		if err != nil {
			return true, err
		}
		if isBackCmd(choice) || choice == "" {
			return true, nil
		}
		ui.Println("Type b to go back.")
	}
}

func cmdWall() *cobra.Command {
	return &cobra.Command{
		Use:   "wall",
		Short: "Show posts on your profile wall",
		RunE: func(cmd *cobra.Command, args []string) error {
			return showWall(cmd.Context())
		},
	}
}

func cmdQuote() *cobra.Command {
	return &cobra.Command{
		Use:   "quote @username",
		Short: "Open an author’s profile wall (clears unread wall quote)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return showQuote(cmd.Context(), args[0])
		},
	}
}

func showQuote(ctx context.Context, username string) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	count, err := c.WallQuote(ctx, username)
	if err != nil {
		return formatErr(err)
	}
	posts, err := c.Wall(ctx, username, 1)
	if err != nil {
		return formatErr(err)
	}
	label := strconv.Itoa(count)
	if count > 10 {
		label = "10+"
	}
	ui.Printf("Wall for @%s (%s new)\n", username, label)
	if len(posts) == 0 {
		ui.Println("No wall posts.")
		return nil
	}
	printPosts(posts)
	return nil
}

func parseQuoteChoice(s string) (username string, ok bool) {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "quote ") {
		return "", false
	}
	u := strings.TrimSpace(s[len("quote "):])
	u = strings.TrimPrefix(u, "@")
	if u == "" || strings.ContainsAny(u, "/\\?") {
		return "", false
	}
	return u, true
}

func showWall(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	u, err := c.Me(ctx)
	if err != nil {
		return formatErr(err)
	}
	posts, err := c.Wall(ctx, u.Username, 1)
	if err != nil {
		return formatErr(err)
	}
	ui.Printf("Wall for @%s\n", u.Username)
	if len(posts) == 0 {
		ui.Println("No wall posts.")
		return nil
	}
	printPosts(posts)
	return nil
}

func cmdPings() *cobra.Command {
	// Manual dispatcher so `cs3 pings past` cannot become an unknown subcommand
	// (same pattern as cmdPost).
	return &cobra.Command{
		Use:   "pings [past]",
		Short: "List pings (or past archive); type a number to open one",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return showPings(cmd.Context())
			}
			if strings.EqualFold(args[0], "past") {
				if len(args) != 1 {
					return fmt.Errorf("usage: cs3 pings past")
				}
				return showPastPings(cmd.Context())
			}
			return fmt.Errorf("unknown pings argument %q (try: cs3 pings or cs3 pings past)", args[0])
		},
	}
}

func cmdReminders() *cobra.Command {
	return &cobra.Command{
		Use:   "reminders",
		Short: "List upcoming reminders; type a number to delete one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return showReminders(cmd.Context())
		},
	}
}

func cmdReport() *cobra.Command {
	return &cobra.Command{
		Use:   "report [replies]",
		Short: "Report replies from moderators",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || (len(args) == 1 && strings.EqualFold(args[0], "replies")) {
				return showReportReplies(cmd.Context())
			}
			return fmt.Errorf("usage: cs3 report replies")
		},
	}
}

func cmdBlocks() *cobra.Command {
	return &cobra.Command{
		Use:   "blocks",
		Short: "List users you have blocked",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return showBlocks(cmd.Context())
		},
	}
}

func cmdBlock() *cobra.Command {
	return &cobra.Command{
		Use:   "block @username",
		Short: "Block a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return blockUser(cmd.Context(), args[0])
		},
	}
}

func cmdUnblock() *cobra.Command {
	return &cobra.Command{
		Use:   "unblock @username",
		Short: "Unblock a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return unblockUser(cmd.Context(), args[0])
		},
	}
}

func showBlocks(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	page := 1
	var all []api.BlockedUser
	for {
		users, hasMore, err := c.Blocks(ctx, page)
		if err != nil {
			return formatErr(err)
		}
		all = append(all, users...)
		if !hasMore {
			break
		}
		page++
		if page > 1000 {
			break
		}
	}
	if len(all) == 0 {
		ui.Println("You have not blocked anyone.")
		return nil
	}
	ui.Printf("Blocked users (%d):\n", len(all))
	for _, u := range all {
		if u.BlockedAt != "" {
			ui.Printf("  @%s · %s UTC\n", u.Username, u.BlockedAt)
		} else {
			ui.Printf("  @%s\n", u.Username)
		}
	}
	ui.Println("Tip: cs3 unblock @username")
	return nil
}

func blockUser(ctx context.Context, username string) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return fmt.Errorf("username is required")
	}
	ui.Println("You are about to block this user. You can unblock them in your settings at any time. But, before you do this we want you to realize that blocking this user means:")
	ui.Println("• They will not be able to see your profile and you will not be able to see theirs")
	ui.Println("• They will not see your posts and you will not see theirs (unless they are logged out and your post happens to be showing temporarily on the website's main page or in the RSS feed as one of the community's latest posts)")
	ui.Println("• They will not be able to immediately see your comments and you will not be able to immediately see theirs (however, either of you will be able to tap to unhide blocked comments temporarily in an effort to keep discussion flow intact)")
	ui.Println("Blocking someone should be a last resort. Don't forget you have private Clicks, your Subs feed, and other post hiding features in your settings.")
	ui.Println("")
	ok, err := ui.Confirm("Do you still want to continue?")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if err := c.BlockUser(ctx, username); err != nil {
		return formatErr(err)
	}
	offline.AddHidden(localUsername(), username)
	syncOfflineHide(ctx, c, localUsername())
	ui.Printf("Blocked @%s.\n", username)
	return nil
}

func unblockUser(ctx context.Context, username string) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return fmt.Errorf("username is required")
	}
	if err := c.UnblockUser(ctx, username); err != nil {
		return formatErr(err)
	}
	syncOfflineHide(ctx, c, localUsername())
	ui.Printf("Unblocked @%s.\n", username)
	return nil
}

func isRelatedPing(p api.Ping) bool {
	if strings.TrimSpace(p.PostID) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(p.Kind)) {
	case "post_comment", "comment_reply":
		return true
	case "mention":
		return strings.TrimSpace(p.CommentID) != ""
	default:
		return false
	}
}

func relatedCommentCount(pings []api.Ping, ping api.Ping) int {
	if !isRelatedPing(ping) {
		return 0
	}
	n := 0
	for _, p := range pings {
		if isRelatedPing(p) && p.PostID == ping.PostID {
			n++
		}
	}
	if ping.RelatedCommentCount > n {
		return ping.RelatedCommentCount
	}
	return n
}

func showPings(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	for {
		pings, count, err := c.Pings(ctx)
		if err != nil {
			return formatErr(err)
		}
		cfg, _ := config.Load()
		var maxID int64
		var newCount int
		for _, p := range pings {
			if p.ID > maxID {
				maxID = p.ID
			}
			if p.ID > cfg.LastSeenPingID {
				newCount++
			}
		}
		if count == 0 || len(pings) == 0 {
			ui.Println("No pings.")
			ui.Println("Tip: type p for past, or: cs3 pings past")
			ui.Println("Upcoming reminders: cs3 reminders")
			if maxID > cfg.LastSeenPingID {
				cfg.LastSeenPingID = maxID
				_ = config.Save(cfg)
			}
			for {
				choice, err := ui.ReadLine("p = past, r = reminders, b = back: ")
				if err != nil {
					return err
				}
				choice = strings.TrimSpace(choice)
				if choice == "" || isBackCmd(choice) {
					return nil
				}
				if strings.EqualFold(choice, "p") || strings.EqualFold(choice, "past") {
					if err := showPastPings(ctx); err != nil {
						return err
					}
					break
				}
				if strings.EqualFold(choice, "r") || strings.EqualFold(choice, "reminders") {
					if err := showReminders(ctx); err != nil {
						return err
					}
					break
				}
				ui.Println("Type p for past, r for reminders, or b to go back.")
			}
			continue
		}
		ui.Printf("%d ping(s) in inbox", count)
		if newCount > 0 {
			ui.Printf(" · %d new since last check", newCount)
		} else {
			ui.Printf(" · no new since last check")
		}
		ui.Println()
		for i, p := range pings {
			mark := " "
			if p.ID > cfg.LastSeenPingID {
				mark = "*"
			}
			printPingLine(i+1, mark, p)
		}
		if maxID > cfg.LastSeenPingID {
			cfg.LastSeenPingID = maxID
			_ = config.Save(cfg)
		}

		for {
			choice, err := ui.ReadLine("Ping # (p = past, r = reminders, b = back): ")
			if err != nil {
				return err
			}
			choice = strings.TrimSpace(choice)
			if choice == "" || isBackCmd(choice) {
				return nil
			}
			if strings.EqualFold(choice, "p") || strings.EqualFold(choice, "past") {
				if err := showPastPings(ctx); err != nil {
					return err
				}
				break
			}
			if strings.EqualFold(choice, "r") || strings.EqualFold(choice, "reminders") {
				if err := showReminders(ctx); err != nil {
					return err
				}
				break
			}
			n, err := strconv.Atoi(choice)
			if err != nil || n < 1 || n > len(pings) {
				ui.Printf("Pick a number between 1 and %d, p for past, r for reminders, or b to go back.\n", len(pings))
				continue
			}
			back, err := openPing(ctx, c, pings, pings[n-1])
			if err != nil {
				if isUnauthorized(err) {
					return err
				}
				ui.Printf("Error: %v\n", err)
				break
			}
			if back {
				return nil
			}
			break
		}
	}
}

func pingSummary(p api.Ping) string {
	summary := strings.TrimSpace(p.Summary)
	if summary == "" {
		switch p.Kind {
		case "wall_post":
			summary = "@" + p.ActorUsername + " wrote on your wall"
		case "mention":
			summary = "@" + p.ActorUsername + " mentioned you"
		default:
			summary = p.Summary
		}
	}
	if p.Kind == "mention" {
		return "\x1b[1m" + summary + "\x1b[0m"
	}
	return summary
}

func printPingLine(n int, mark string, p api.Ping) {
	summary := pingSummary(p)
	if p.Kind == "click_posts" {
		ui.Printf("%d.%s %s\n   %s\n", n, mark, summary, p.CreatedAt)
		return
	}
	ui.Printf("%d.%s %s\n   @%s · %s\n", n, mark, summary, p.ActorUsername, p.CreatedAt)
}

func printPastPingLine(n int, p api.Ping, when string) {
	summary := pingSummary(p)
	if p.Kind == "click_posts" {
		ui.Printf("%d. %s\n   %s\n", n, summary, when)
		return
	}
	ui.Printf("%d. %s\n   @%s · %s\n", n, summary, p.ActorUsername, when)
}

func showClickPosts(ctx context.Context, c *api.Client, slug string) error {
	click, posts, gate, hasMore, err := c.Click(ctx, slug)
	if err != nil {
		return err
	}
	name := click.Name
	if name == "" {
		name = slug
	}
	ui.Println(name)
	if gate {
		ui.Println("You are not a member of this Click.")
		return nil
	}
	if len(posts) == 0 {
		ui.Println("No posts.")
		return nil
	}
	printPosts(posts)
	if hasMore {
		ui.Println()
		ui.Println("More posts in this Click.")
	}
	return nil
}

func openPing(ctx context.Context, c *api.Client, pings []api.Ping, ping api.Ping) (backToMenu bool, err error) {
	dismissRelated := false
	if relatedCommentCount(pings, ping) > 1 {
		ok, err := ui.Confirm("There are multiple pings related to this post. Go ahead and dismiss all related pings since you're going there now?")
		if err != nil {
			return false, err
		}
		dismissRelated = ok
	}
	target, err := c.PingGo(ctx, ping.ID, dismissRelated)
	if err != nil {
		return false, formatErr(err)
	}
	switch target.Type {
	case "post":
		if target.ID != "" {
			return showPostThread(ctx, target.ID)
		}
	case "click":
		if target.Slug != "" {
			if err := showClickPosts(ctx, c, target.Slug); err != nil {
				return false, err
			}
		}
	case "report_replies":
		if err := showReportReplies(ctx); err != nil {
			return false, err
		}
	case "url":
		if target.URL != "" {
			ui.Printf("Polling Place is on the website: %s\n", target.URL)
		} else {
			ui.Println("Ping cleared.")
		}
	default:
		ui.Println("Ping cleared.")
	}
	return false, nil
}

func showReportReplies(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	page := 1
	shown := 0
	for {
		replies, hasMore, err := c.ReportReplies(ctx, page)
		if err != nil {
			return formatErr(err)
		}
		if page == 1 && len(replies) == 0 {
			ui.Println("No report replies yet.")
			return nil
		}
		for _, r := range replies {
			shown++
			about := "a report"
			if strings.TrimSpace(r.ReportedUsername) != "" {
				about = "@" + r.ReportedUsername
			}
			ui.Printf("\n%d) About %s · %s\n", shown, about, r.CreatedAt)
			reason := strings.TrimSpace(r.ReportReason)
			if reason != "" {
				runes := []rune(reason)
				if len(runes) > 120 {
					reason = string(runes[:117]) + "…"
				}
				ui.Printf("Your report: %s\n", reason)
			}
			ui.Println(r.Body)
		}
		if !hasMore {
			return nil
		}
		ok, err := ui.Confirm("Load more?")
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		page++
	}
}

func formatRemindAtLocal(utc string) string {
	const layout = "2006-01-02 15:04:05"
	when, err := time.ParseInLocation(layout, strings.TrimSpace(utc), time.UTC)
	if err != nil {
		when, err = time.ParseInLocation("2006-01-02 15:04", strings.TrimSpace(utc), time.UTC)
		if err != nil {
			return utc
		}
	}
	return when.Local().Format("2006-01-02 15:04")
}

func printReminderLine(n int, r api.Reminder) {
	if strings.TrimSpace(r.PostID) == "" {
		ui.Printf("%d) Reminder unavailable\n   %s\n", n, formatRemindAtLocal(r.RemindAt))
		return
	}
	ui.Printf("%d) %s\n   %s · post %s\n", n, r.Excerpt, formatRemindAtLocal(r.RemindAt), r.PostID)
}

func showReminders(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	page := 1
	var all []api.Reminder
	for {
		reminders, hasMore, err := c.Reminders(ctx, page)
		if err != nil {
			return formatErr(err)
		}
		if page == 1 && len(reminders) == 0 {
			ui.Println("No upcoming reminders.")
			return nil
		}
		all = append(all, reminders...)
		for i, r := range reminders {
			n := len(all) - len(reminders) + i + 1
			printReminderLine(n, r)
		}
		if hasMore {
			more, err := ui.Confirm("Load more")
			if err != nil {
				return err
			}
			if more {
				page++
				continue
			}
		}
		break
	}

	for {
		choice, err := ui.ReadLine("Reminder # to delete (b = back): ")
		if err != nil {
			return err
		}
		choice = strings.TrimSpace(choice)
		if choice == "" || isBackCmd(choice) {
			return nil
		}
		n, err := strconv.Atoi(choice)
		if err != nil || n < 1 || n > len(all) {
			ui.Printf("Pick a number between 1 and %d, or b to go back.\n", len(all))
			continue
		}
		r := all[n-1]
		ok, err := ui.Confirm("Delete this reminder?")
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := c.ReminderDelete(ctx, r.ID); err != nil {
			if isUnauthorized(err) {
				return formatErr(err)
			}
			var ae *api.APIError
			if errors.As(err, &ae) && ae.Status == 404 {
				ui.Println("That reminder is no longer upcoming.")
				all = append(all[:n-1], all[n:]...)
			} else {
				ui.Printf("Error: %v\n", formatErr(err))
				continue
			}
		} else {
			ui.Println("Reminder deleted.")
			all = append(all[:n-1], all[n:]...)
		}
		if len(all) == 0 {
			ui.Println("No upcoming reminders.")
			return nil
		}
		for i, rem := range all {
			printReminderLine(i+1, rem)
		}
	}
}

func showPastPings(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	page := 1
	var all []api.Ping
	for {
		pings, hasMore, err := c.PingsPast(ctx, page)
		if err != nil {
			return formatErr(err)
		}
		if page == 1 && len(pings) == 0 {
			ui.Println("No past pings.")
			return nil
		}
		all = append(all, pings...)
		for i, p := range pings {
			n := len(all) - len(pings) + i + 1
			when := p.OpenedAt
			if when == "" {
				when = p.CreatedAt
			}
			printPastPingLine(n, p, when)
		}
		if hasMore {
			more, err := ui.Confirm("Load more")
			if err != nil {
				return err
			}
			if more {
				page++
				continue
			}
		}
		break
	}

	for {
		choice, err := ui.ReadLine("Ping # (c = clear all, b = back): ")
		if err != nil {
			return err
		}
		choice = strings.TrimSpace(choice)
		if choice == "" || isBackCmd(choice) {
			return nil
		}
		if strings.EqualFold(choice, "c") || strings.EqualFold(choice, "clear") {
			ok, err := ui.Confirm("Delete all past pings? This cannot be undone")
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			if err := c.PingsPastClear(ctx); err != nil {
				return formatErr(err)
			}
			ui.Println("Past pings cleared.")
			return nil
		}
		n, err := strconv.Atoi(choice)
		if err != nil || n < 1 || n > len(all) {
			ui.Printf("Pick a number between 1 and %d, c to clear all, or b to go back.\n", len(all))
			continue
		}
		_, err = openPing(ctx, c, []api.Ping{all[n-1]}, all[n-1])
		if err != nil {
			if isUnauthorized(err) {
				return err
			}
			ui.Printf("Error: %v\n", err)
			continue
		}
	}
}

func cmdSettings() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show or change account preferences",
		RunE: func(cmd *cobra.Command, args []string) error {
			return settingsInteractive(cmd.Context())
		},
	}
	cmd.AddCommand(
		settingsGet(),
		settingsSet(),
		settingsFederate(),
	)
	return cmd
}

func settingsFederate() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "federate",
		Short: "Fediverse destination and Mastodon connect",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client(true)
			if err != nil {
				return err
			}
			u, err := c.Me(cmd.Context())
			if err != nil {
				return formatErr(err)
			}
			printFederate(u)
			return nil
		},
	}
	cmd.AddCommand(settingsFederateMastodon(), settingsFederateFinish(), settingsFederateDisconnect())
	return cmd
}

func settingsFederateMastodon() *cobra.Command {
	var host, username string
	cmd := &cobra.Command{
		Use:   "mastodon",
		Short: "Start Mastodon OAuth (prints authorize URL)",
		RunE: func(cmd *cobra.Command, args []string) error {
			host = strings.TrimSpace(host)
			if host == "" {
				return fmt.Errorf("--host is required (e.g. mastodon.social)")
			}
			c, err := client(true)
			if err != nil {
				return err
			}
			url, err := c.MastodonStart(cmd.Context(), host, username)
			if err != nil {
				return formatErr(err)
			}
			ui.Println("Open this URL in a browser, authorize, then run: cs3 settings federate finish --code …")
			ui.Println("(the browser page shows the finish code)")
			ui.Println(url)
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "Mastodon server hostname")
	cmd.Flags().StringVar(&username, "username", "", "expected username on that server (optional)")
	return cmd
}

func settingsFederateFinish() *cobra.Command {
	var code string
	cmd := &cobra.Command{
		Use:   "finish",
		Short: "Attach a Mastodon OAuth that finished in the browser",
		RunE: func(cmd *cobra.Command, args []string) error {
			code = strings.TrimSpace(code)
			if code == "" {
				var err error
				code, err = ui.ReadLine("Finish code from the browser page: ")
				if err != nil {
					return err
				}
				code = strings.TrimSpace(code)
			}
			if code == "" {
				return fmt.Errorf("--code is required (from the browser page after authorize)")
			}
			c, err := client(true)
			if err != nil {
				return err
			}
			u, err := c.MastodonFinish(cmd.Context(), code)
			if err != nil {
				return formatErr(err)
			}
			ui.Println("Mastodon connected.")
			printFederate(u)
			return nil
		},
	}
	cmd.Flags().StringVar(&code, "code", "", "one-time finish code from the browser page")
	return cmd
}

func settingsFederateDisconnect() *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect",
		Short: "Disconnect Mastodon and turn Fediverse sharing off",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client(true)
			if err != nil {
				return err
			}
			u, err := c.MastodonDisconnect(cmd.Context())
			if err != nil {
				return formatErr(err)
			}
			ui.Println("Disconnected.")
			printFederate(u)
			return nil
		},
	}
}

func printFederate(u api.User) {
	ui.Printf("  federate:              %s\n", onOff(u.FederateGlobal))
	dest := strings.ToLower(strings.TrimSpace(u.FederateDestination))
	if dest != "mastodon" {
		dest = "cs3"
	}
	ui.Printf("  destination:           %s\n", dest)
	ui.Printf("  federate comments:     %s\n", onOff(u.FederateComments))
	if u.Mastodon != nil && u.Mastodon.Host != "" && u.Mastodon.Username != "" {
		ui.Printf("  mastodon:              @%s@%s\n", u.Mastodon.Username, u.Mastodon.Host)
	} else {
		ui.Println("  mastodon:              (not connected)")
	}
}

func settingsGet() *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "Print current settings",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := client(true)
			if err != nil {
				return err
			}
			u, err := c.Me(cmd.Context())
			if err != nil {
				return formatErr(err)
			}
			printSettingsLoaded(cmd.Context(), c, u)
			return nil
		},
	}
}

func settingsSet() *cobra.Command {
	var (
		theme, font, timezone, petName, username, password, federateDest, blockPhrase, blockRegex                                                                                                                  string
		sound, profilePosts, blockInvites, pings, postCommentPings, commentReplyPings, wallPostPings, digest, digestAway, hideBubbles, hidePrompts, showFullPosts, showFullComments, fed, fedComments, petDisabled string
		blockPhraseOn, blockRegexOn, blockPhraseMainOnly, blockRegexMainOnly                                                                                                                                       string
		offlineOn, offlineLimit, offlineThreads                                                                                                                                                                    string
		offlineClear                                                                                                                                                                                               bool
	)
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Update one or more settings (use on/off for booleans)",
		RunE: func(cmd *cobra.Command, args []string) error {
			patch := map[string]any{}
			if theme != "" {
				patch["ui_theme"] = theme
			}
			if font != "" {
				patch["ui_font"] = font
			}
			if timezone != "" {
				patch["timezone"] = timezone
			}
			boolFields := map[string]*string{
				"sound_enabled":                       &sound,
				"allow_profile_posts":                 &profilePosts,
				"block_click_invites":                 &blockInvites,
				"allow_pings":                         &pings,
				"allow_post_comment_pings":            &postCommentPings,
				"allow_comment_reply_pings":           &commentReplyPings,
				"allow_wall_post_pings":               &wallPostPings,
				"email_ping_digest":                   &digest,
				"email_ping_digest_if_away":           &digestAway,
				"pet_disabled":                        &petDisabled,
				"hide_bubbled_posts":                  &hideBubbles,
				"hide_prompts":                        &hidePrompts,
				"show_full_posts":                     &showFullPosts,
				"show_full_comments":                  &showFullComments,
				"block_content_phrase_on":             &blockPhraseOn,
				"block_content_phrase_main_feed_only": &blockPhraseMainOnly,
				"block_content_regex_on":              &blockRegexOn,
				"block_content_regex_main_feed_only":  &blockRegexMainOnly,
				"federate_global":                     &fed,
				"federate_comments":                   &fedComments,
			}
			for k, ptr := range boolFields {
				if *ptr == "" {
					continue
				}
				v, err := parseOnOff(*ptr)
				if err != nil {
					return fmt.Errorf("%s: %w", k, err)
				}
				patch[k] = v
			}
			if cmd.Flags().Changed("block-phrase") {
				patch["block_content_phrase"] = strings.TrimSpace(blockPhrase)
			}
			if cmd.Flags().Changed("block-regex") {
				patch["block_content_regex"] = strings.TrimSpace(blockRegex)
			}
			if federateDest != "" {
				d := strings.ToLower(strings.TrimSpace(federateDest))
				if d != "cs3" && d != "mastodon" {
					return fmt.Errorf("federate-destination must be cs3 or mastodon")
				}
				patch["federate_destination"] = d
			}
			hasPetName := cmd.Flags().Changed("pet-name")
			if hasPetName {
				petName = strings.TrimSpace(petName)
				if petName == "" {
					return fmt.Errorf("pet name is required")
				}
			}
			hasUsername := cmd.Flags().Changed("username")
			if hasUsername {
				username = strings.TrimSpace(username)
				if username == "" {
					return fmt.Errorf("username is required")
				}
			}
			localOffline := cmd.Flags().Changed("offline") || cmd.Flags().Changed("offline-limit") || cmd.Flags().Changed("offline-threads") || offlineClear
			if localOffline {
				if err := applyOfflineSettings(offlineOn, offlineLimit, offlineThreads, offlineClear, cmd.Flags().Changed("offline"), cmd.Flags().Changed("offline-limit"), cmd.Flags().Changed("offline-threads")); err != nil {
					return err
				}
			}
			if len(patch) == 0 && !hasPetName && !hasUsername {
				if localOffline {
					ui.Println("Saved on this device.")
					printOfflinePrefs(localUsername())
					return nil
				}
				return fmt.Errorf("pass at least one flag (see cs3 settings set -h)")
			}
			c, err := client(true)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var (
				u          api.User
				pet        *api.Pet
				petErr     error
				prefErr    error
				userErr    error
				savedPet   bool
				savedPrefs bool
				savedUser  bool
			)
			if hasPetName {
				named, err := c.NamePet(ctx, petName)
				if err != nil {
					petErr = err
				} else {
					savedPet = true
					pet = &named
				}
			}
			if hasUsername {
				pass := password
				if pass == "" {
					var perr error
					pass, perr = ui.ReadPassword("Current password: ")
					if perr != nil {
						return perr
					}
				}
				if strings.TrimSpace(pass) == "" {
					return fmt.Errorf("password is required")
				}
				updated, err := c.UpdateUsername(ctx, username, pass)
				if err != nil {
					userErr = err
				} else {
					savedUser = true
					u = updated
				}
			}
			if len(patch) > 0 {
				var warnings []string
				u, warnings, prefErr = c.UpdateSettings(ctx, patch)
				if prefErr == nil {
					savedPrefs = true
					for _, w := range warnings {
						ui.Printf("Warning: %s\n", w)
					}
				}
			}
			if u.Username == "" {
				if me, err := c.Me(ctx); err == nil {
					u = me
				}
			}
			var loadErr error
			if pet == nil {
				pet, loadErr = fetchPetPeek(ctx, c)
			}
			allOk := petErr == nil && prefErr == nil && userErr == nil
			if savedUser && u.Username != "" {
				if cfg, err := config.Load(); err == nil {
					cfg.Username = u.Username
					_ = config.Save(cfg)
				}
			}
			if savedPrefs || savedUser {
				hideUser := localUsername()
				if u.Username != "" {
					hideUser = u.Username
				}
				syncOfflineHide(ctx, c, hideUser)
			}
			if allOk {
				ui.Println("Saved.")
			} else {
				if savedUser {
					ui.Println("Username saved.")
				}
				if savedPet {
					ui.Println("Pet name saved.")
				}
				if savedPrefs {
					ui.Println("Preferences saved.")
				}
			}
			if u.Username != "" {
				printSettings(u, pet, loadErr)
			}
			errs := []string{}
			if userErr != nil {
				errs = append(errs, fmt.Sprintf("username: %v", formatErr(userErr)))
			}
			if petErr != nil {
				errs = append(errs, fmt.Sprintf("pet name: %v", formatErr(petErr)))
			}
			if prefErr != nil {
				errs = append(errs, fmt.Sprintf("preferences: %v", formatErr(prefErr)))
			}
			if len(errs) > 0 {
				return fmt.Errorf("%s", strings.Join(errs, "; "))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&theme, "theme", "", "system|light|dark")
	cmd.Flags().StringVar(&font, "font", "", "courier|ibm-plex-mono|source-code-pro|jetbrains-mono|atkinson-hyperlegible|literata")
	cmd.Flags().StringVar(&timezone, "timezone", "", "IANA timezone for features like bubbled posts (e.g. America/New_York)")
	cmd.Flags().StringVar(&sound, "sound", "", "on|off - website UI sounds")
	cmd.Flags().StringVar(&profilePosts, "profile-posts", "", "on|off - allow visitors on profile")
	cmd.Flags().StringVar(&blockInvites, "block-invites", "", "on|off - block directed Click invitations")
	cmd.Flags().StringVar(&pings, "pings", "", "on|off - @mention pings")
	cmd.Flags().StringVar(&postCommentPings, "post-comment-pings", "", "on|off - pings when someone comments on your posts")
	cmd.Flags().StringVar(&commentReplyPings, "comment-reply-pings", "", "on|off - pings when someone comments after you")
	cmd.Flags().StringVar(&wallPostPings, "wall-post-pings", "", "on|off - pings when someone posts on your wall")
	cmd.Flags().StringVar(&digest, "email-digest", "", "on|off - daily unread ping email")
	cmd.Flags().StringVar(&digestAway, "email-ping-digest-if-away", "", "on|off - send the digest only after more than 2 days away")
	cmd.Flags().StringVar(&petDisabled, "pet-disabled", "", "on|off - hide your pet")
	cmd.Flags().StringVar(&hideBubbles, "hide-bubbles", "", "on|off - hide bubbled posts from main feed")
	cmd.Flags().StringVar(&hidePrompts, "hide-prompts", "", "on|off - turn off prompts and hide Prompt replies from main feed")
	cmd.Flags().StringVar(&showFullPosts, "show-full-posts", "", "on|off - turn off truncated posts (no More button on website/iOS)")
	cmd.Flags().StringVar(&showFullComments, "show-full-comments", "", "on|off - turn off truncated comments (no More button on website)")
	cmd.Flags().StringVar(&blockPhraseOn, "block-phrase-on", "", "on|off - block posts/comments containing a phrase")
	cmd.Flags().StringVar(&blockPhrase, "block-phrase", "", "word or phrase to hide from feeds (with --block-phrase-on)")
	cmd.Flags().StringVar(&blockPhraseMainOnly, "block-phrase-main-only", "", "on|off - phrase filter only on main feed")
	cmd.Flags().StringVar(&blockRegexOn, "block-regex-on", "", "on|off - block posts/comments matching a PHP regex")
	cmd.Flags().StringVar(&blockRegex, "block-regex", "", "PHP regex with delimiters (with --block-regex-on)")
	cmd.Flags().StringVar(&blockRegexMainOnly, "block-regex-main-only", "", "on|off - regex filter only on main feed")
	cmd.Flags().StringVar(&fed, "federate", "", "on|off - share main feed + own wall posts to Fediverse")
	cmd.Flags().StringVar(&federateDest, "federate-destination", "", "cs3|mastodon - where sharing goes when on")
	cmd.Flags().StringVar(&fedComments, "federate-comments", "", "on|off - also share comments (requires federate on)")
	cmd.Flags().StringVar(&petName, "pet-name", "", "companion name (max 24)")
	cmd.Flags().StringVar(&username, "username", "", "new username (max 3 lifetime changes; prompts for password)")
	cmd.Flags().StringVar(&password, "password", "", "current password (optional with --username; otherwise prompted)")
	cmd.Flags().StringVar(&offlineOn, "offline", "", "on|off — store posts and comments on this device")
	cmd.Flags().StringVar(&offlineLimit, "offline-limit", "", "5|10|20 — maximum cache size in MB")
	cmd.Flags().StringVar(&offlineThreads, "offline-threads", "", "on|off — keep recently opened discussions")
	cmd.Flags().BoolVar(&offlineClear, "offline-clear", false, "delete cached posts and comments on this device")
	return cmd
}

func applyOfflineSettings(enabled, limit, threads string, clear, setEnabled, setLimit, setThreads bool) error {
	user := localUsername()
	if user == "" {
		return fmt.Errorf("log in first")
	}
	prefs := offline.LoadPrefs(user)
	if setEnabled {
		on, err := parseOnOff(enabled)
		if err != nil {
			return fmt.Errorf("offline: %w", err)
		}
		prefs.Enabled = on
	}
	if setLimit {
		n, err := strconv.Atoi(strings.TrimSpace(limit))
		if err != nil || (n != 5 && n != 10 && n != 20) {
			return fmt.Errorf("offline limit must be 5, 10, or 20")
		}
		prefs.LimitMB = n
	}
	if setThreads {
		on, err := parseOnOff(threads)
		if err != nil {
			return fmt.Errorf("offline threads: %w", err)
		}
		prefs.KeepThreads = on
	}
	if err := offline.SavePrefs(user, prefs); err != nil {
		return err
	}
	if clear {
		return offline.ClearContent(user)
	}
	return nil
}

func printOfflinePrefs(username string) {
	if username == "" {
		return
	}
	prefs := offline.LoadPrefs(username)
	ui.Println("Offline Reading (This Device):")
	ui.Printf("  enabled:               %s\n", onOff(prefs.Enabled))
	ui.Printf("  limit:                 %d MB\n", prefs.LimitMB)
	ui.Printf("  keep discussions:      %s\n", onOff(prefs.KeepThreads))
}

func settingsInteractive(ctx context.Context) error {
	c, err := client(true)
	if err != nil {
		return err
	}
	u, err := c.Me(ctx)
	if err != nil {
		return formatErr(err)
	}
	printSettingsLoaded(ctx, c, u)
	ui.Println()
	ui.Println("1) Theme")
	ui.Println("2) Font")
	ui.Println("Bubbled Posts")
	ui.Println("  (old posts that get bubbled to the top of the main feed once a day)")
	ui.Println("3) Toggle hide bubbled posts")
	ui.Println("4) Timezone")
	ui.Println("5) Toggle UI sounds")
	ui.Println("6) Toggle visitors on profile")
	ui.Println("7) Toggle block Click invitations")
	ui.Println("8) Toggle @mention pings")
	ui.Println("9) Toggle comments-on-your-posts pings")
	ui.Println("10) Toggle comments-after-you pings")
	ui.Println("11) Toggle wall-post pings")
	ui.Println("12) Toggle email ping digest")
	ui.Println("13) Toggle Fediverse sharing")
	ui.Println("14) Pet name")
	ui.Println("15) Change username (max 3 times)")
	ui.Println("16) Toggle digest only if away more than 2 days")
	ui.Println("17) Toggle disable pet")
	ui.Println("18) Fediverse destination (cs3|mastodon)")
	ui.Println("19) Connect Mastodon")
	ui.Println("20) Disconnect Mastodon")
	ui.Println("21) Toggle also share comments")
	ui.Println("22) Blocked Users")
	ui.Println("23) Toggle turn off prompts")
	ui.Println("24) Blocked Posts phrase filter")
	ui.Println("25) Blocked Posts regex filter")
	ui.Println("26) Toggle turn off truncated posts")
	ui.Println("27) Toggle turn off truncated comments")
	ui.Println("0) Back")
	choice, err := ui.ReadLine("Choice: ")
	if err != nil || choice == "" || choice == "0" {
		return nil
	}
	if choice == "14" {
		return setPetNameInteractive(ctx, c, u)
	}
	if choice == "15" {
		return setUsernameInteractive(ctx, c, u)
	}
	if choice == "18" {
		return setFederateDestinationInteractive(ctx, c)
	}
	if choice == "19" {
		return connectMastodonInteractive(ctx, c)
	}
	if choice == "20" {
		u2, err := c.MastodonDisconnect(ctx)
		if err != nil {
			return formatErr(err)
		}
		ui.Println("Disconnected.")
		printSettingsLoaded(ctx, c, u2)
		return nil
	}
	if choice == "22" {
		return blockedUsersInteractive(ctx)
	}
	if choice == "24" {
		return setBlockContentPhraseInteractive(ctx, c, u)
	}
	if choice == "25" {
		return setBlockContentRegexInteractive(ctx, c, u)
	}
	patch := map[string]any{}
	switch choice {
	case "1":
		v, err := ui.ReadLine("Theme (system|light|dark): ")
		if err != nil {
			return err
		}
		if v == "" {
			return fmt.Errorf("theme is required")
		}
		patch["ui_theme"] = v
	case "2":
		ui.Println("Fonts: courier, ibm-plex-mono, source-code-pro, jetbrains-mono, atkinson-hyperlegible, literata")
		v, err := ui.ReadLine("Font: ")
		if err != nil {
			return err
		}
		if v == "" {
			return fmt.Errorf("font is required")
		}
		patch["ui_font"] = v
	case "3":
		patch["hide_bubbled_posts"] = !u.HideBubbledPosts
	case "4":
		v, err := ui.ReadLine(fmt.Sprintf("Timezone IANA (blank = %s): ", api.LocalTimezone()))
		if err != nil {
			return err
		}
		if v == "" {
			v = api.LocalTimezone()
		}
		patch["timezone"] = v
	case "5":
		patch["sound_enabled"] = !u.SoundEnabled
	case "6":
		patch["allow_profile_posts"] = !u.AllowProfilePosts
	case "7":
		patch["block_click_invites"] = !u.BlockClickInvites
	case "8":
		patch["allow_pings"] = !u.AllowPings
	case "9":
		patch["allow_post_comment_pings"] = !u.AllowPostCommentPings
	case "10":
		patch["allow_comment_reply_pings"] = !u.AllowCommentReplyPings
	case "11":
		patch["allow_wall_post_pings"] = !u.AllowWallPostPings
	case "12":
		patch["email_ping_digest"] = !u.EmailPingDigest
	case "13":
		patch["federate_global"] = !u.FederateGlobal
	case "16":
		patch["email_ping_digest_if_away"] = !u.EmailPingDigestIfAway
	case "17":
		patch["pet_disabled"] = !u.PetDisabled
	case "21":
		patch["federate_comments"] = !u.FederateComments
	case "23":
		patch["hide_prompts"] = !u.HidePrompts
	case "26":
		patch["show_full_posts"] = !u.ShowFullPosts
	case "27":
		patch["show_full_comments"] = !u.ShowFullComments
	default:
		return fmt.Errorf("unknown choice")
	}
	u2, warnings, err := c.UpdateSettings(ctx, patch)
	if err != nil {
		return formatErr(err)
	}
	for _, w := range warnings {
		ui.Printf("Warning: %s\n", w)
	}
	ui.Println("Saved.")
	printSettingsLoaded(ctx, c, u2)
	return nil
}

func setBlockContentPhraseInteractive(ctx context.Context, c *api.Client, u api.User) error {
	ui.Println("Block posts and comments containing a word or phrase (case-insensitive).")
	ui.Printf("Currently: %s", onOff(u.BlockContentPhraseOn))
	if u.BlockContentPhrase != "" {
		ui.Printf(" · %s", u.BlockContentPhrase)
	}
	ui.Printf(" · main feed only: %s", onOff(u.BlockContentPhraseMainFeedOnly))
	ui.Println()
	on, err := ui.Confirm("Turn on phrase filter?")
	if err != nil {
		return err
	}
	phrase := u.BlockContentPhrase
	if on {
		v, err := ui.ReadLine("Word or phrase: ")
		if err != nil {
			return err
		}
		phrase = strings.TrimSpace(v)
		if phrase == "" {
			return fmt.Errorf("enter a word or phrase, or turn this off")
		}
		if len([]rune(phrase)) > 100 {
			return fmt.Errorf("phrase is too long (max 100)")
		}
	}
	// Default Enter to the current preference so re-saving does not clear main-feed-only.
	var mainOnly bool
	if u.BlockContentPhraseMainFeedOnly {
		mainOnly, err = ui.ConfirmDefaultYes("Only let this affect the main feed?")
	} else {
		mainOnly, err = ui.Confirm("Only let this affect the main feed?")
	}
	if err != nil {
		return err
	}
	u2, warnings, err := c.UpdateSettings(ctx, map[string]any{
		"block_content_phrase_on":             on,
		"block_content_phrase":                phrase,
		"block_content_phrase_main_feed_only": mainOnly,
	})
	if err != nil {
		return formatErr(err)
	}
	for _, w := range warnings {
		ui.Printf("Warning: %s\n", w)
	}
	ui.Println("Saved.")
	printSettingsLoaded(ctx, c, u2)
	return nil
}

func setBlockContentRegexInteractive(ctx context.Context, c *api.Client, u api.User) error {
	ui.Println("Block posts and comments matching a PHP regular expression (include delimiters).")
	ui.Println("Examples: /#\\S+/u  ·  /(?i)\\b(?:tree|rock)\\b/u")
	ui.Printf("Currently: %s", onOff(u.BlockContentRegexOn))
	if u.BlockContentRegex != "" {
		ui.Printf(" · %s", u.BlockContentRegex)
	}
	ui.Printf(" · main feed only: %s", onOff(u.BlockContentRegexMainFeedOnly))
	ui.Println()
	on, err := ui.Confirm("Turn on regex filter?")
	if err != nil {
		return err
	}
	pattern := u.BlockContentRegex
	if on {
		v, err := ui.ReadLine("Regular expression: ")
		if err != nil {
			return err
		}
		pattern = strings.TrimSpace(v)
		if pattern == "" {
			return fmt.Errorf("enter a regular expression, or turn this off")
		}
		if len(pattern) > 200 {
			return fmt.Errorf("regular expression is too long (max 200)")
		}
	}
	var mainOnly bool
	if u.BlockContentRegexMainFeedOnly {
		mainOnly, err = ui.ConfirmDefaultYes("Only let this affect the main feed?")
	} else {
		mainOnly, err = ui.Confirm("Only let this affect the main feed?")
	}
	if err != nil {
		return err
	}
	u2, warnings, err := c.UpdateSettings(ctx, map[string]any{
		"block_content_regex_on":             on,
		"block_content_regex":                pattern,
		"block_content_regex_main_feed_only": mainOnly,
	})
	if err != nil {
		return formatErr(err)
	}
	for _, w := range warnings {
		ui.Printf("Warning: %s\n", w)
	}
	ui.Println("Saved.")
	printSettingsLoaded(ctx, c, u2)
	return nil
}

func setFederateDestinationInteractive(ctx context.Context, c *api.Client) error {
	v, err := ui.ReadLine("Destination (cs3|mastodon): ")
	if err != nil {
		return err
	}
	d := strings.ToLower(strings.TrimSpace(v))
	if d != "cs3" && d != "mastodon" {
		return fmt.Errorf("destination must be cs3 or mastodon")
	}
	u2, warnings, err := c.UpdateSettings(ctx, map[string]any{"federate_destination": d})
	if err != nil {
		return formatErr(err)
	}
	for _, w := range warnings {
		ui.Printf("Warning: %s\n", w)
	}
	ui.Println("Saved.")
	printSettingsLoaded(ctx, c, u2)
	return nil
}

func blockedUsersInteractive(ctx context.Context) error {
	if err := showBlocks(ctx); err != nil {
		return err
	}
	line, err := ui.ReadLine("Unblock @username (blank = back): ")
	if err != nil {
		return err
	}
	line = strings.TrimSpace(line)
	if line == "" || isBackCmd(line) {
		return nil
	}
	return unblockUser(ctx, line)
}

func connectMastodonInteractive(ctx context.Context, c *api.Client) error {
	host, err := ui.ReadLine("Mastodon server (e.g. mastodon.social): ")
	if err != nil {
		return err
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return fmt.Errorf("host is required")
	}
	username, err := ui.ReadLine("Username on that server (optional): ")
	if err != nil {
		return err
	}
	url, err := c.MastodonStart(ctx, host, username)
	if err != nil {
		return formatErr(err)
	}
	ui.Println("Open this URL in a browser, authorize, then run: cs3 settings federate finish --code …")
	ui.Println("(the browser page shows the finish code)")
	ui.Println(url)
	return nil
}

func setPetNameInteractive(ctx context.Context, c *api.Client, u api.User) error {
	current, err := fetchPetPeek(ctx, c)
	if err != nil {
		ui.Printf("Current pet name: (unavailable)\n")
		ui.Printf("Warning: could not load pet name: %v\n", formatErr(err))
	} else {
		ui.Printf("Current pet name: %s\n", formatPetName(current, nil))
	}
	v, err := ui.ReadLine("Pet name: ")
	if err != nil {
		return err
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return fmt.Errorf("pet name is required")
	}
	named, err := c.NamePet(ctx, v)
	if err != nil {
		return formatErr(err)
	}
	ui.Println("Saved.")
	printSettings(u, &named, nil)
	return nil
}

func setUsernameInteractive(ctx context.Context, c *api.Client, u api.User) error {
	ui.Printf("Current username: @%s\n", u.Username)
	ui.Println("You can change your username up to 3 times.")
	ui.Printf("%d of 3 changes left.\n", u.UsernameChangesRemaining)
	if u.UsernameChangesRemaining < 1 {
		ui.Println("You have used all 3 username changes.")
		return nil
	}
	name, err := ui.ReadLine("New username: ")
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("username is required")
	}
	pass, err := ui.ReadPassword("Current password: ")
	if err != nil {
		return err
	}
	if strings.TrimSpace(pass) == "" {
		return fmt.Errorf("password is required")
	}
	updated, err := c.UpdateUsername(ctx, name, pass)
	if err != nil {
		return formatErr(err)
	}
	if cfg, cfgErr := config.Load(); cfgErr == nil && updated.Username != "" {
		cfg.Username = updated.Username
		_ = config.Save(cfg)
	}
	syncOfflineHide(ctx, c, updated.Username)
	ui.Println("Saved.")
	printSettingsLoaded(ctx, c, updated)
	return nil
}

func cmdInstallPath() *cobra.Command {
	return &cobra.Command{
		Use:   "install-path",
		Short: "Copy this binary into a user directory on PATH",
		RunE: func(cmd *cobra.Command, args []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			exe, err = filepath.EvalSymlinks(exe)
			if err != nil {
				return err
			}
			var destDir string
			switch runtime.GOOS {
			case "windows":
				base := os.Getenv("LOCALAPPDATA")
				if base == "" {
					home, err := os.UserHomeDir()
					if err != nil {
						return err
					}
					base = filepath.Join(home, "AppData", "Local")
				}
				destDir = filepath.Join(base, "cs3")
			default:
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				destDir = filepath.Join(home, "bin")
			}
			if err := os.MkdirAll(destDir, 0o755); err != nil {
				return err
			}
			name := "cs3"
			if runtime.GOOS == "windows" {
				name = "cs3.exe"
			}
			dest := filepath.Join(destDir, name)
			if err := copyFileAtomic(exe, dest, 0o755); err != nil {
				return err
			}
			ui.Printf("Installed to %s\n", dest)
			ui.Println("Ensure that directory is on your PATH, then reopen the terminal.")
			if runtime.GOOS != "windows" {
				ui.Printf("Example: echo 'export PATH=\"$HOME/bin:$PATH\"' >> ~/.zshrc\n")
			}
			return nil
		},
	}
}

func copyFileAtomic(src, dest string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, ".tmp-cs3-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return err
	}
	ok = true
	return nil
}

func printPet(ctx context.Context, c *api.Client, disabled bool) {
	if disabled {
		return
	}
	p, err := c.Pet(ctx)
	if err != nil || p.Face == "" {
		return
	}
	line := p.Face
	if name := formatPetName(&p, nil); name != "(unnamed)" {
		line += "  " + name
	}
	if p.Mood != "" {
		line += "  (" + p.Mood + ")"
	}
	ui.Println(line)
	if p.Mood == "sleep" {
		ui.Println("Z z z")
	}
	if p.Speech != nil {
		speech := strings.TrimSpace(*p.Speech)
		if speech != "" {
			// Hungry API copy mentions press-and-hold for web/iOS; CLI has no feed gesture.
			if p.Mood == "hungry" {
				if i := strings.IndexByte(speech, '\n'); i >= 0 {
					speech = strings.TrimSpace(speech[:i])
				}
			}
			ui.Println(speech)
		}
	}
}

func runMenu(ctx context.Context) error {
	ui.PrintBanner()
	base, _ := config.BaseURL()
	ui.Printf("Server: %s\n", base)

	_, err := auth.LoadToken()
	loggedIn := err == nil
	if loggedIn {
		if c, err := client(true); err == nil {
			if u, err := c.Me(ctx); err == nil {
				ui.Printf("Signed in as @%s\n", u.Username)
				printPet(ctx, c, u.PetDisabled)
			} else {
				ui.Println("Session expired or invalid — please log in again.")
				clearLocalSession()
				loggedIn = false
			}
		}
	} else {
		ui.Println("Not signed in.")
	}
	ui.Println()

	for {
		if !loggedIn {
			ui.Println("1) Log in")
			ui.Println("2) Help")
			ui.Println("0) Quit")
			choice, err := ui.ReadLine("> ")
			if err != nil || choice == "0" || choice == "q" || choice == "quit" {
				return nil
			}
			if isHelpCmd(choice) {
				printMenuHelp()
				ui.Println()
				continue
			}
			if choice == "1" {
				if err := doLogin(ctx); err != nil {
					ui.Printf("Error: %v\n", err)
					continue
				}
				loggedIn = true
			}
			continue
		}

		promptRestorable := false
		if c, err := client(true); err == nil {
			if _, rest, err := c.WritingPromptState(ctx); err == nil && rest != nil && strings.TrimSpace(rest.Text) != "" {
				promptRestorable = true
			}
		}
		ui.Println("1) Latest feed")
		ui.Println("2) Help")
		ui.Println("3) Compose a thought")
		if promptRestorable {
			ui.Println("p) Answer today's prompt")
		}
		ui.Println("4) My posts")
		ui.Println("5) My profile wall")
		ui.Println("6) Pings")
		ui.Println("7) Search")
		ui.Println("8) Settings")
		ui.Println("9) Log out")
		ui.Println("10) Report replies")
		ui.Println("11) Chat")
		ui.Println("12) Upcoming reminders")
		ui.Println("0) Quit")
		choice, err := ui.ReadLine("> ")
		if err != nil || choice == "0" || choice == "q" || choice == "quit" {
			return nil
		}
		choice = strings.TrimSpace(choice)
		var runErr error
		if isHelpCmd(choice) {
			printMenuHelp()
		} else {
			switch strings.ToLower(choice) {
			case "1":
				runErr = browseLatestFeed(ctx)
			case "3":
				runErr = composePost(ctx, true)
			case "p":
				runErr = composeAnswerPrompt(ctx)
			case "4":
				runErr = showMine(ctx, true)
			case "5":
				runErr = showWall(ctx)
			case "6":
				runErr = showPings(ctx)
			case "7":
				q, err := ui.ReadLine("Query: ")
				if err != nil {
					runErr = err
				} else {
					q = strings.TrimSpace(q)
					if utf8.RuneCountInString(q) < 2 {
						runErr = fmt.Errorf("query must be at least 2 characters")
					} else {
						runErr = showSearch(ctx, q)
					}
				}
			case "8":
				runErr = settingsInteractive(ctx)
			case "9":
				if c, err := client(true); err == nil {
					_ = c.Logout(ctx)
				}
				clearLocalSession()
				loggedIn = false
				ui.Println("Logged out.")
			case "10":
				runErr = showReportReplies(ctx)
			case "11":
				runErr = runChat(ctx)
			case "12":
				runErr = showReminders(ctx)
			default:
				ui.Println("Unknown choice.")
			}
		}
		if runErr != nil {
			ui.Printf("Error: %v\n", runErr)
			if isUnauthorized(runErr) {
				loggedIn = false
			}
		}
		ui.Println()
	}
}

func printPosts(posts []api.Post) {
	for i, p := range posts {
		if i > 0 {
			ui.Println()
			ui.Println("---")
		}
		kind := ""
		snippet := ui.Truncate(ui.FormatBodyPlain(p.Body), 120)
		if p.IsArt {
			kind = "art · "
			snippet = ui.FormatArt(p.Body, p.ArtColors, true)
		} else if p.IsPoll {
			kind = "poll · "
		}
		meta := formatUsername(p.Username, p.WallQuoteCount)
		if p.IsBubbled {
			meta = "bubbled • " + meta
		}
		ui.Printf("%2d. %s · %s%s · %d comments · %s\n",
			i+1, meta, kind, p.CreatedAt, p.CommentCount, p.ID)
		if p.IsBubbled {
			ui.Printf("    %s\n", bubbleNotice)
		}
		printWritingPromptQuoteLine(p.WritingPromptText, 100)
		ui.Printf("    %s\n", snippet)
	}
}

const bubbleNotice = "This post didn't get enough love, so we bubbled it back up for a bit."

func formatUsername(username string, wallQuoteCount int) string {
	if wallQuoteCount > 0 {
		label := strconv.Itoa(wallQuoteCount)
		if wallQuoteCount > 10 {
			label = "10+"
		}
		return "@" + username + " \"" + label
	}
	return "@" + username
}

func postPermalinkContext(post api.Post) string {
	scope := strings.ToLower(strings.TrimSpace(post.Scope))
	if scope == "click" {
		name := strings.TrimSpace(post.ClickName)
		if name == "" {
			name = strings.TrimSpace(post.ClickSlug)
		}
		if name != "" {
			return " (in " + name + ")"
		}
	}
	if scope == "profile" {
		owner := strings.TrimSpace(post.ProfileUsername)
		if owner != "" {
			return " (on @" + owner + "'s Wall)"
		}
	}
	return ""
}

func printSettingsLoaded(ctx context.Context, c *api.Client, u api.User) {
	pet, err := fetchPetPeek(ctx, c)
	printSettings(u, pet, err)
}

func printSettings(u api.User, pet *api.Pet, petErr error) {
	ui.Printf("Account: @%s\n", u.Username)
	ui.Printf("  username changes:      %d of 3 left (max 3 lifetime)\n", u.UsernameChangesRemaining)
	ui.Printf("  theme:                 %s\n", u.UITheme)
	ui.Printf("  font:                  %s\n", u.UIFont)
	ui.Printf("  full posts (no More):     %s\n", onOff(u.ShowFullPosts))
	ui.Printf("  full comments (no More):  %s\n", onOff(u.ShowFullComments))
	ui.Println("Bubbled Posts:")
	ui.Println("  (old posts that get bubbled to the top of the main feed once a day)")
	ui.Printf("  hide bubbled posts:    %s\n", onOff(u.HideBubbledPosts))
	ui.Printf("  prompts off:           %s\n", onOff(u.HidePrompts))
	ui.Println("Blocked Posts:")
	ui.Printf("  phrase filter:         %s\n", onOff(u.BlockContentPhraseOn))
	if u.BlockContentPhrase != "" {
		ui.Printf("  phrase:                %s\n", u.BlockContentPhrase)
	}
	ui.Printf("  phrase main feed only: %s\n", onOff(u.BlockContentPhraseMainFeedOnly))
	ui.Printf("  regex filter:          %s\n", onOff(u.BlockContentRegexOn))
	if u.BlockContentRegex != "" {
		ui.Printf("  regex:                 %s\n", u.BlockContentRegex)
	}
	ui.Printf("  regex main feed only:  %s\n", onOff(u.BlockContentRegexMainFeedOnly))
	tz := u.Timezone
	if tz == "" {
		tz = "auto (" + api.LocalTimezone() + ")"
	}
	ui.Printf("  timezone:              %s\n", tz)
	ui.Printf("  sound:                 %s\n", onOff(u.SoundEnabled))
	ui.Printf("  profile posts:         %s\n", onOff(u.AllowProfilePosts))
	ui.Printf("  block invites:         %s\n", onOff(u.BlockClickInvites))
	ui.Printf("  mention pings:         %s\n", onOff(u.AllowPings))
	ui.Printf("  post comment pings:    %s\n", onOff(u.AllowPostCommentPings))
	ui.Printf("  comment reply pings:   %s\n", onOff(u.AllowCommentReplyPings))
	ui.Printf("  wall post pings:       %s\n", onOff(u.AllowWallPostPings))
	ui.Printf("  email ping digest:     %s\n", onOff(u.EmailPingDigest))
	ui.Printf("  digest if away:        %s\n", onOff(u.EmailPingDigestIfAway))
	printFederate(u)
	ui.Printf("  pet name:              %s\n", formatPetName(pet, petErr))
	ui.Printf("  pet disabled:          %s\n", onOff(u.PetDisabled))
	if petErr != nil {
		ui.Printf("Warning: could not load pet name: %v\n", formatErr(petErr))
	}
	printOfflinePrefs(u.Username)
}

func fetchPetPeek(ctx context.Context, c *api.Client) (*api.Pet, error) {
	p, err := c.PetPeek(ctx)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func formatPetName(pet *api.Pet, petErr error) string {
	if petErr != nil {
		return "(unavailable)"
	}
	if pet == nil || !pet.Named || pet.Name == nil {
		return "(unnamed)"
	}
	name := strings.Join(strings.Fields(*pet.Name), " ")
	if name == "" {
		return "(unnamed)"
	}
	return name
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func parseOnOff(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on", "1", "true", "yes":
		return true, nil
	case "off", "0", "false", "no":
		return false, nil
	default:
		return false, fmt.Errorf("use on or off")
	}
}

func indentBody(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	parts := strings.Split(s, "\n")
	for i := range parts {
		if i == 0 {
			continue
		}
		parts[i] = "   " + parts[i]
	}
	return strings.Join(parts, "\n")
}
