import imaplib
import email

IMAP_SERVER = "imap.qq.com"
IMAP_USER = "1378484330@qq.com"
IMAP_PASS = "yqiqcdcokvkujgbc"

mail = imaplib.IMAP4_SSL(IMAP_SERVER)
mail.login(IMAP_USER, IMAP_PASS)
mail.select("INBOX")
status, messages = mail.search(None, "UNSEEN")
mail_ids = messages[0].split()
print(f"Found {len(mail_ids)} UNSEEN emails. Marking all as SEEN...")
for m_id in mail_ids:
    mail.store(m_id, '+FLAGS', '\Seen')
mail.logout()
print("✅ All UNSEEN emails marked as read!")
